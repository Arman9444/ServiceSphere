package fraud

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// AdminRoutes: /admin/fraud/*
func (h *Handler) AdminRoutes(r chi.Router) {
	r.Get("/fraud/flags", h.list)
	r.Patch("/fraud/flags/{id}", h.review)
	r.Post("/fraud/scan", h.scan)
	r.Get("/fraud/rules", h.rules)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	pg := httpx.ParsePagination(r, 20)
	q := r.URL.Query()
	status := q.Get("status")
	if !q.Has("status") {
		status = "open"
	}
	if status == "all" {
		status = ""
	}
	list, total, err := h.svc.List(r.Context(), status, q.Get("severity"), pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) review(w http.ResponseWriter, r *http.Request) {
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
	f, err := h.svc.Review(r.Context(), p, id, in.Status, in.Note)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, f)
}

func (h *Handler) scan(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := h.svc.RequestScan(r.Context(), p)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]any{"data": map[string]any{"job_id": id}})
}

func (h *Handler) rules(w http.ResponseWriter, r *http.Request) {
	httpx.OK(w, Rules)
}
