package rag

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// PublicRoutes: POST /knowledge/ask (login optional; visibility follows the caller's role).
func (h *Handler) PublicRoutes(r chi.Router) {
	r.Post("/knowledge/ask", h.ask)
}

// AdminRoutes: /admin/knowledge/documents CRUD and re-indexing.
func (h *Handler) AdminRoutes(r chi.Router) {
	r.Route("/knowledge/documents", func(r chi.Router) {
		r.Get("/", h.list)
		r.Post("/", h.create)
		r.Get("/{id}", h.get)
		r.Put("/{id}", h.update)
		r.Delete("/{id}", h.delete)
		r.Post("/{id}/reindex", h.reindex)
	})
	r.Post("/knowledge/reindex", h.reindexAll)
	r.Post("/knowledge/search", h.adminSearch)
}

func (h *Handler) ask(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Question string `json:"question"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	var (
		uid  *uuid.UUID
		role auth.Role
	)
	if p, ok := auth.FromContext(r.Context()); ok {
		id := p.UserID
		uid, role = &id, p.Role
	}
	ans, err := h.svc.Ask(r.Context(), uid, role, in.Question)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, ans)
}

// adminSearch shows raw retrieval results for a role, to debug what the assistant sees.
func (h *Handler) adminSearch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Query string `json:"query"`
		Role  string `json:"role"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	role := auth.Role(in.Role)
	if in.Role == "" {
		role = auth.RoleAdmin
	}
	ps, err := h.svc.Retrieve(r.Context(), in.Query, role, 8)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, map[string]any{"passages": ps, "coverage": coverage(in.Query, ps)})
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	pg := httpx.ParsePagination(r, 50)
	docs, total, err := h.svc.ListDocuments(r.Context(), pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, docs, pg, total)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	d, err := h.svc.GetDocument(r.Context(), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, d)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in DocumentInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	d, err := h.svc.CreateDocument(r.Context(), p, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, d)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in DocumentInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	d, err := h.svc.UpdateDocument(r.Context(), p, id, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, d)
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteDocument(r.Context(), p, id); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) reindex(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	d, err := h.svc.Reindex(r.Context(), p, id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, d)
}

func (h *Handler) reindexAll(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	if err := h.svc.ReindexAll(r.Context(), p); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]any{"data": map[string]any{"status": "started"}})
}
