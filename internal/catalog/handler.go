package catalog

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/provider"
)

type Handler struct {
	svc       *Service
	providers *provider.Service
}

func NewHandler(s *Service, providers *provider.Service) *Handler {
	return &Handler{svc: s, providers: providers}
}

func (h *Handler) PublicRoutes(r chi.Router) {
	r.Get("/categories", h.categories)
	r.Get("/services/{idOrSlug}", h.get)
}

// WorkspaceRoutes: /provider/services
func (h *Handler) WorkspaceRoutes(r chi.Router) {
	r.Get("/", h.mine)
	r.Post("/", h.create)
	r.Get("/{id}", h.getMine)
	r.Patch("/{id}", h.update)
	r.Delete("/{id}", h.delete)
	r.Post("/{id}/images", h.addImage)
	r.Delete("/{id}/images/{imageId}", h.deleteImage)
}

// FavoriteRoutes: /me/favorites
func (h *Handler) FavoriteRoutes(r chi.Router) {
	r.Get("/", h.favorites)
	r.Put("/{kind}/{id}", h.addFavorite)
	r.Delete("/{kind}/{id}", h.removeFavorite)
}

// AdminRoutes: /admin
func (h *Handler) AdminRoutes(r chi.Router) {
	r.Get("/categories", h.adminCategories)
	r.Post("/categories", h.createCategory)
	r.Put("/categories/{id}", h.updateCategory)
	r.Delete("/categories/{id}", h.deleteCategory)
	r.Get("/services", h.adminList)
	r.Patch("/services/{id}/moderation", h.moderate)
}

func viewer(r *http.Request) *auth.Principal {
	if p, ok := auth.FromContext(r.Context()); ok {
		return &p
	}
	return nil
}

func (h *Handler) categories(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.Categories(r.Context())
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=60")
	httpx.OK(w, list)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	l, err := h.svc.Get(r.Context(), viewer(r), chi.URLParam(r, "idOrSlug"))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, l)
}

func (h *Handler) mine(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	list, err := h.svc.Mine(r.Context(), p)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, list)
}

func (h *Handler) getMine(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	l, err := h.svc.Get(r.Context(), &p, chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, l)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in ListingInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	l, err := h.svc.Create(r.Context(), p, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, l)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in ListingInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	l, err := h.svc.Update(r.Context(), p, id, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, l)
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.Delete(r.Context(), p, id); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) addImage(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	file, _, err := provider.MultipartFile(w, r, "file", MaxImageBytes)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	defer file.Close()
	img, err := h.svc.AddImage(r.Context(), p, id, r.FormValue("alt_text"), file)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, img)
}

func (h *Handler) deleteImage(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	imgID, err := httpx.URLParamUUID(r, "imageId")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteImage(r.Context(), p, id, imgID); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) favorites(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	f, err := h.svc.Favorites(r.Context(), p, h.providers)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, f)
}

func (h *Handler) setFavorite(w http.ResponseWriter, r *http.Request, on bool) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.SetFavorite(r.Context(), p, chi.URLParam(r, "kind"), id, on); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) addFavorite(w http.ResponseWriter, r *http.Request)    { h.setFavorite(w, r, true) }
func (h *Handler) removeFavorite(w http.ResponseWriter, r *http.Request) { h.setFavorite(w, r, false) }

func (h *Handler) createCategory(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in CategoryInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	c, err := h.svc.CreateCategory(r.Context(), p, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, c)
}

func (h *Handler) updateCategory(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in CategoryInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.UpdateCategory(r.Context(), p, id, in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) deleteCategory(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteCategory(r.Context(), p, id); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) adminList(w http.ResponseWriter, r *http.Request) {
	pg := httpx.ParsePagination(r, 20)
	list, total, err := h.svc.AdminList(r.Context(), httpx.QueryString(r, "q"), httpx.QueryString(r, "status"), pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) moderate(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in struct {
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.Moderate(r.Context(), p, id, in.Status, in.Note); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

// adminCategories: GET /admin/categories — all categories, inactive included.
// service_count here counts every service in the category, not only public ones.
func (h *Handler) adminCategories(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.AdminCategories(r.Context())
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, list)
}
