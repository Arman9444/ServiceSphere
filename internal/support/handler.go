package support

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// Routes for any logged-in user: /support/tickets, /disputes.
func (h *Handler) Routes(r chi.Router) {
	r.Post("/support/tickets", h.createTicket)
	r.Get("/support/tickets", h.listTickets)
	r.Get("/support/tickets/{id}", h.getTicket)
	r.Post("/support/tickets/{id}/messages", h.addMessage)
	r.Get("/disputes", h.listDisputes)
	r.Get("/disputes/{id}", h.getDispute)
	r.Post("/disputes/{id}/response", h.respond)
}

// BookingRoutes: POST /bookings/{id}/dispute.
func (h *Handler) BookingRoutes(r chi.Router) { r.Post("/{id}/dispute", h.openDispute) }

// AdminRoutes: ticket queue and dispute decisions.
func (h *Handler) AdminRoutes(r chi.Router) {
	r.Get("/tickets", h.adminTickets)
	r.Get("/tickets/{id}", h.getTicket)
	r.Patch("/tickets/{id}", h.updateTicket)
	r.Post("/tickets/{id}/messages", h.addMessage)
	r.Post("/tickets/{id}/suggest-reply", h.suggestReply)
	r.Get("/disputes", h.listDisputes)
	r.Get("/disputes/{id}", h.getDispute)
	r.Post("/disputes/{id}/review", h.review)
	r.Post("/disputes/{id}/resolution", h.resolve)
}

func principal(r *http.Request) auth.Principal {
	p, _ := auth.MustFromContext(r.Context())
	return p
}

func (h *Handler) createTicket(w http.ResponseWriter, r *http.Request) {
	var in CreateTicketInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	t, err := h.svc.CreateTicket(r.Context(), principal(r), in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, t)
}

func (h *Handler) listTickets(w http.ResponseWriter, r *http.Request) {
	pg := httpx.ParsePagination(r, 20)
	list, total, err := h.svc.ListTickets(r.Context(), principal(r), r.URL.Query().Get("status"), pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) adminTickets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pg := httpx.ParsePagination(r, 20)
	list, total, err := h.svc.AdminTickets(r.Context(), AdminFilter{Status: q.Get("status"), Urgency: q.Get("urgency"),
		Category: q.Get("category"), Department: q.Get("department"), Q: q.Get("q")}, pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) getTicket(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	t, err := h.svc.GetTicket(r.Context(), principal(r), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, t)
}

func (h *Handler) addMessage(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in struct {
		Body     string `json:"body"`
		Internal bool   `json:"internal"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	t, err := h.svc.AddMessage(r.Context(), principal(r), id, in.Body, in.Internal)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, t)
}

func (h *Handler) updateTicket(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in TicketUpdate
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	t, err := h.svc.UpdateTicket(r.Context(), principal(r), id, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, t)
}

func (h *Handler) suggestReply(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	d, err := h.svc.SuggestReply(r.Context(), principal(r), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, d)
}

func (h *Handler) openDispute(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in OpenDisputeInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	d, err := h.svc.OpenDispute(r.Context(), principal(r), id, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, d)
}

func (h *Handler) listDisputes(w http.ResponseWriter, r *http.Request) {
	pg := httpx.ParsePagination(r, 20)
	list, total, err := h.svc.ListDisputes(r.Context(), principal(r), r.URL.Query().Get("status"), pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) getDispute(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	d, err := h.svc.GetDispute(r.Context(), principal(r), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, d)
}

func (h *Handler) respond(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	d, err := h.svc.ProviderRespond(r.Context(), principal(r), id, in.Body)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, d)
}

func (h *Handler) review(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	d, err := h.svc.MarkUnderReview(r.Context(), principal(r), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, d)
}

func (h *Handler) resolve(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in ResolveInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	d, err := h.svc.Resolve(r.Context(), principal(r), id, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, d)
}
