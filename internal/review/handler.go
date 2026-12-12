package review

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// PublicRoutes: reviews of a service / provider.
func (h *Handler) PublicRoutes(r chi.Router) {
	r.Get("/services/{id}/reviews", h.forService)
	r.Get("/providers/{id}/reviews", h.forProvider)
}

// InsightsRoute: GET /providers/{id}/review-insights (public). Registered
// separately so the server can rate-limit it: a cache miss may call the model.
func (h *Handler) InsightsRoute(r chi.Router) {
	r.Get("/providers/{id}/review-insights", h.insights)
}

// BookingRoutes: POST /bookings/{id}/review (customer).
func (h *Handler) BookingRoutes(r chi.Router) { r.Post("/{id}/review", h.create) }

// Routes: respond / report (authenticated).
func (h *Handler) Routes(r chi.Router) {
	r.Post("/reviews/{id}/response", h.respond)
	r.Post("/reviews/{id}/report", h.report)
}

// MeRoutes: GET /me/reviews.
func (h *Handler) MeRoutes(r chi.Router) { r.Get("/reviews", h.mine) }

// ProviderRoutes: GET /provider/reviews.
func (h *Handler) ProviderRoutes(r chi.Router) { r.Get("/reviews", h.inbox) }

// AdminRoutes: moderation.
func (h *Handler) AdminRoutes(r chi.Router) {
	r.Get("/reviews", h.adminList)
	r.Patch("/reviews/{id}/moderation", h.moderate)
}

func (h *Handler) forService(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	pg := httpx.ParsePagination(r, 10)
	list, total, err := h.svc.ForService(r.Context(), id, r.URL.Query().Get("sort"), pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) forProvider(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	pg := httpx.ParsePagination(r, 10)
	list, total, err := h.svc.ForProvider(r.Context(), id, pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) insights(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	ins, err := h.svc.Insights(r.Context(), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, map[string]any{"engine": ins.Engine, "rating_avg": ins.RatingAvg, "rating_count": ins.RatingCount,
		"distribution": ins.Distribution, "sentiment": ins.Sentiment, "aspects": ins.Aspects, "top_complaints": ins.TopComplaints,
		"top_praise": ins.TopPraise, "summary": ins.Summary, "trend": ins.Trend})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	p, _ := auth.MustFromContext(r.Context())
	if p.Role != auth.RoleCustomer {
		httpx.Error(w, r, errForbidden())
		return
	}
	var in CreateInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	rv, err := h.svc.Create(r.Context(), p, id, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, rv)
}

func (h *Handler) respond(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	p, _ := auth.MustFromContext(r.Context())
	if p.Role != auth.RoleProvider {
		httpx.Error(w, r, errForbidden())
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	rv, err := h.svc.Respond(r.Context(), p, id, in.Body)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, rv)
}

func (h *Handler) report(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	p, _ := auth.MustFromContext(r.Context())
	if err := h.svc.Report(r.Context(), p, id, in.Reason); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) mine(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	pg := httpx.ParsePagination(r, 20)
	list, total, err := h.svc.Mine(r.Context(), p, pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) inbox(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	pg := httpx.ParsePagination(r, 20)
	list, total, err := h.svc.ProviderInbox(r.Context(), p, pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) adminList(w http.ResponseWriter, r *http.Request) {
	pg := httpx.ParsePagination(r, 20)
	list, total, err := h.svc.AdminList(r.Context(), r.URL.Query().Get("status"), r.URL.Query().Get("reported") == "true", pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) moderate(w http.ResponseWriter, r *http.Request) {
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
	p, _ := auth.MustFromContext(r.Context())
	rv, err := h.svc.Moderate(r.Context(), p, id, in.Status, in.Note)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, rv)
}

func errForbidden() error { return apperr.Forbidden("") }
