package analytics

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// MeRoutes: GET /me/dashboard (customer).
func (h *Handler) MeRoutes(r chi.Router) { r.Get("/dashboard", h.customer) }

// ProviderRoutes: GET /provider/dashboard, GET /provider/analytics?weeks=26.
func (h *Handler) ProviderRoutes(r chi.Router) {
	r.Get("/dashboard", h.provider)
	r.Get("/analytics", h.providerAnalytics)
}

// AdminRoutes: GET /admin/dashboard, GET /admin/forecast?weeks=8.
func (h *Handler) AdminRoutes(r chi.Router) {
	r.Get("/dashboard", h.admin)
	r.Get("/forecast", h.adminForecast)
}

func (h *Handler) customer(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	d, err := h.svc.CustomerDashboard(r.Context(), p)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, d)
}

func (h *Handler) provider(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	d, err := h.svc.ProviderDashboard(r.Context(), p)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, d)
}

func (h *Handler) providerAnalytics(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	d, err := h.svc.ProviderAnalytics(r.Context(), p, httpx.QueryInt(r, "weeks", 26))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, d)
}

func (h *Handler) admin(w http.ResponseWriter, r *http.Request) {
	d, err := h.svc.AdminDashboard(r.Context())
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, d)
}

func (h *Handler) adminForecast(w http.ResponseWriter, r *http.Request) {
	weeks := min(max(httpx.QueryInt(r, "weeks", 8), 1), 26)
	d, err := h.svc.AdminForecast(r.Context(), weeks)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, d)
}
