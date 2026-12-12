package bizai

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// ProviderRoutes: GET /provider/insights; POST /provider/insights/ask is mounted
// separately (Ask) so the router can rate-limit it.
func (h *Handler) ProviderRoutes(r chi.Router) { r.Get("/insights", h.insights) }

func (h *Handler) insights(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	rep, err := h.svc.Insights(r.Context(), p)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, rep)
}

func (h *Handler) Ask(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in struct {
		Question string `json:"question"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	a, err := h.svc.Ask(r.Context(), p, in.Question)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, a)
}
