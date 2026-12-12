package recommendation

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// PublicRoutes: GET /recommendations (auth optional)
func (h *Handler) PublicRoutes(r chi.Router) { r.Get("/recommendations", h.list) }

// Routes: POST /recommendations/events (authenticated)
func (h *Handler) Routes(r chi.Router) { r.Post("/recommendations/events", h.event) }

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	limit := httpx.QueryInt(r, "limit", 12)
	var (
		items []Item
		meta  Meta
		err   error
	)
	if sid := r.URL.Query().Get("service_id"); sid != "" {
		id, perr := uuid.Parse(sid)
		if perr != nil {
			httpx.Error(w, r, apperr.Validation(map[string]string{"service_id": "must be a UUID"}))
			return
		}
		items, meta, err = h.svc.Similar(r.Context(), id, limit)
	} else {
		var viewer *auth.Principal
		if p, ok := auth.FromContext(r.Context()); ok {
			viewer = &p
		}
		items, meta, err = h.svc.ForUser(r.Context(), viewer, limit)
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": items, "meta": meta})
}

func (h *Handler) event(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ServiceID uuid.UUID `json:"service_id"`
		Event     string    `json:"event"`
		Strategy  string    `json:"strategy"`
		Position  *int      `json:"position"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	p, _ := auth.MustFromContext(r.Context())
	if err := h.svc.RecordEvent(r.Context(), p, in.ServiceID, in.Event, in.Strategy, in.Position); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}
