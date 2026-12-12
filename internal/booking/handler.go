package booking

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// PublicRoutes: availability is public.
func (h *Handler) PublicRoutes(r chi.Router) {
	r.Get("/services/{id}/slots", h.slots)
	r.Get("/services/{id}/next-available", h.nextAvailable)
}

// Routes: /bookings (authenticated). Booking creation is mounted separately with idempotency.
func (h *Handler) Routes(r chi.Router) {
	r.Get("/", h.list)
	r.Get("/{id}", h.get)
	r.Get("/{id}/history", h.history)
	r.Post("/{id}/status", h.transition)
	r.Post("/{id}/cancel", h.cancel)
	r.Post("/{id}/reschedule", h.reschedule)
}

// AdminList: GET /admin/bookings (List already scopes by role; admins see all).
func (h *Handler) AdminList(w http.ResponseWriter, r *http.Request) { h.list(w, r) }

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in CreateInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	b, err := h.svc.Create(r.Context(), p, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, b)
}

func (h *Handler) slots(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	date := httpx.QueryString(r, "date")
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}
	ds, err := h.svc.AvailableSlots(r.Context(), id, date)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, ds)
}

func (h *Handler) nextAvailable(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	days := httpx.QueryInt(r, "days", 14)
	if days < 1 || days > 60 {
		days = 14
	}
	list, err := h.svc.NextAvailable(r.Context(), id, time.Now(), days)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if list == nil {
		list = []DaySlots{}
	}
	httpx.OK(w, list)
}

func parseTimeParam(r *http.Request, key string) (*time.Time, error) {
	v := httpx.QueryString(r, key)
	if v == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return &t, nil
	}
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return &t, nil
	}
	return nil, apperr.Validation(map[string]string{key: "must be RFC 3339 or YYYY-MM-DD"})
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	from, err := parseTimeParam(r, "from")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	to, err := parseTimeParam(r, "to")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	pg := httpx.ParsePagination(r, 20)
	list, total, err := h.svc.List(r.Context(), p, ListFilter{Status: httpx.QueryString(r, "status"), From: from, To: to,
		Query: httpx.QueryString(r, "q"), Page: pg})
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	b, err := h.svc.Get(r.Context(), p, id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, b)
}

func (h *Handler) history(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	list, err := h.svc.History(r.Context(), p, id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, list)
}

func (h *Handler) transition(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	b, err := h.svc.Transition(r.Context(), p, id, Status(in.Status), in.Reason)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, b)
}

func (h *Handler) cancel(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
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
	b, err := h.svc.Cancel(r.Context(), p, id, in.Reason)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, b)
}

func (h *Handler) reschedule(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in struct {
		StartsAt time.Time `json:"starts_at"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	b, err := h.svc.Reschedule(r.Context(), p, id, in.StartsAt)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, b)
}
