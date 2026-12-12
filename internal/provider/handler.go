package provider

import (
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// PublicRoutes: /providers
func (h *Handler) PublicRoutes(r chi.Router) {
	r.Get("/", h.list)
	r.Get("/compare", h.compare)
	r.Get("/{idOrSlug}", h.get)
	r.Get("/{id}/availability", h.publicAvailability)
}

// WorkspaceRoutes: /provider (role provider)
func (h *Handler) WorkspaceRoutes(r chi.Router) {
	r.Get("/profile", h.myProfile)
	r.Patch("/profile", h.updateProfile)
	r.Get("/availability", h.getAvailability)
	r.Put("/availability", h.putAvailability)
	r.Post("/availability/exceptions", h.addException)
	r.Delete("/availability/exceptions/{id}", h.deleteException)
	r.Get("/verification", h.myDocuments)
	r.Post("/verification", h.submitDocument)
	r.Get("/verification/{id}/file", h.documentFile)
}

// AdminRoutes: /admin
func (h *Handler) AdminRoutes(r chi.Router) {
	r.Get("/verifications", h.queue)
	r.Get("/verifications/documents/{id}/file", h.documentFile)
	r.Post("/providers/{id}/verification", h.decide)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	pg := httpx.ParsePagination(r, 12)
	minRating := 0.0
	if v := httpx.QueryInt(r, "min_rating", 0); v > 0 && v <= 5 {
		minRating = float64(v)
	}
	list, total, err := h.svc.List(r.Context(), ListFilter{
		Query: httpx.QueryString(r, "q"), City: httpx.QueryString(r, "city"), Category: httpx.QueryString(r, "category"),
		Sort: httpx.QueryString(r, "sort"), MinRating: minRating, Page: pg})
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if list == nil {
		list = []Profile{}
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) compare(w http.ResponseWriter, r *http.Request) {
	var ids []uuid.UUID
	for _, raw := range strings.Split(httpx.QueryString(r, "ids"), ",") {
		if id, err := uuid.Parse(strings.TrimSpace(raw)); err == nil {
			ids = append(ids, id)
		}
	}
	list, err := h.svc.Compare(r.Context(), ids)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, list)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	var viewer *auth.Principal
	if p, ok := auth.FromContext(r.Context()); ok {
		viewer = &p
	}
	p, err := h.svc.Public(r.Context(), viewer, chi.URLParam(r, "idOrSlug"))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, p)
}

// publicAvailability shows weekly hours (not bookings) so customers can plan.
func (h *Handler) publicAvailability(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	rules, err := h.svc.Rules(r.Context(), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, map[string]any{"rules": orEmpty(rules)})
}

func (h *Handler) myProfile(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	prof, err := h.svc.ByUser(r.Context(), p.UserID)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, prof)
}

func (h *Handler) updateProfile(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in UpdateInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	prof, err := h.svc.Update(r.Context(), p, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, prof)
}

func (h *Handler) getAvailability(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	pid, err := IDForUser(r.Context(), h.svc.pool, p.UserID)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	rules, err := h.svc.Rules(r.Context(), pid)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	exc, err := h.svc.Exceptions(r.Context(), pid, time.Now().AddDate(0, 0, -1))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, map[string]any{"rules": orEmpty(rules), "exceptions": orEmpty(exc)})
}

func (h *Handler) putAvailability(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in struct {
		Rules []WeeklyRule `json:"rules"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	rules, err := h.svc.ReplaceRules(r.Context(), p, in.Rules)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, map[string]any{"rules": orEmpty(rules)})
}

func (h *Handler) addException(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in Exception
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	e, err := h.svc.AddException(r.Context(), p, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, e)
}

func (h *Handler) deleteException(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteException(r.Context(), p, id); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) myDocuments(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	pid, err := IDForUser(r.Context(), h.svc.pool, p.UserID)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	docs, err := h.svc.Documents(r.Context(), pid)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, orEmpty(docs))
}

// submitDocument accepts multipart/form-data with fields document_type and file.
func (h *Handler) submitDocument(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	file, header, err := MultipartFile(w, r, "file", MaxDocumentBytes)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	defer file.Close()
	doc, err := h.svc.SubmitDocument(r.Context(), p, r.FormValue("document_type"), header, file)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, doc)
}

func (h *Handler) documentFile(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	f, ct, err := h.svc.OpenDocument(r.Context(), p, id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = io.Copy(w, f)
}

func (h *Handler) queue(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.VerificationQueue(r.Context(), httpx.QueryString(r, "status"))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, orEmpty(list))
}

func (h *Handler) decide(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.Decide(r.Context(), p, id, in.Decision, in.Note); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

// MultipartFile extracts one uploaded file, enforcing a size limit before parsing.
func MultipartFile(w http.ResponseWriter, r *http.Request, field string, maxBytes int64) (io.ReadCloser, string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+64<<10)
	if err := r.ParseMultipartForm(maxBytes + 64<<10); err != nil {
		return nil, "", apperr.Invalid("invalid_upload", "Upload must be multipart/form-data and within the size limit.")
	}
	f, hdr, err := r.FormFile(field)
	if err != nil {
		return nil, "", apperr.Validation(map[string]string{field: "file is required"})
	}
	return f, hdr.Filename, nil
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
