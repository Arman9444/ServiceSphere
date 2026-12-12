package payment

import (
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// Initiate: POST /bookings/{id}/payments (mounted with idempotency middleware).
func (h *Handler) Initiate(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	pay, err := h.svc.Initiate(r.Context(), p, id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, pay)
}

// Invoice: GET /bookings/{id}/invoice
func (h *Handler) Invoice(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	inv, err := h.svc.Invoice(r.Context(), p, id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, inv)
}

// Routes: /payments (authenticated)
func (h *Handler) Routes(r chi.Router) {
	r.Get("/", h.mine)
	r.Get("/{id}", h.get)
	r.Get("/sandbox/sessions/{session}", h.sandboxSession)
	r.Post("/sandbox/sessions/{session}/complete", h.sandboxComplete)
}

func (h *Handler) AdminRoutes(r chi.Router) {
	r.Get("/payments", h.adminPayments)
	r.Get("/refunds", h.adminRefunds)
	r.Post("/refunds/{id}/decision", h.decide)
}

// Earnings: GET /provider/earnings
func (h *Handler) Earnings(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	e, err := h.svc.ProviderEarnings(r.Context(), p)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, e)
}

// Webhook: POST /webhooks/payments/{gateway} — public, authenticated by signature.
func (h *Handler) Webhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
	if err != nil {
		httpx.Error(w, r, apperr.Invalid("unreadable_body", "Could not read body."))
		return
	}
	if err := h.svc.HandleWebhook(r.Context(), chi.URLParam(r, "gateway"), r.Header, body); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, map[string]bool{"received": true})
}

func (h *Handler) mine(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	pg := httpx.ParsePagination(r, 20)
	list, total, err := h.svc.ListMine(r.Context(), p, pg)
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
	pay, err := h.svc.Get(r.Context(), p, id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, pay)
}

func (h *Handler) sandboxSession(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	ss, err := h.svc.SandboxSession(r.Context(), p, chi.URLParam(r, "session"))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, ss)
}

func (h *Handler) sandboxComplete(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in struct {
		Outcome string `json:"outcome"` // succeed | fail
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if in.Outcome != "succeed" && in.Outcome != "fail" {
		httpx.Error(w, r, apperr.Validation(map[string]string{"outcome": "must be succeed or fail"}))
		return
	}
	if err := h.svc.SandboxComplete(r.Context(), p, chi.URLParam(r, "session"), in.Outcome == "succeed"); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]any{"data": map[string]string{"status": "processing"}})
}

func (h *Handler) adminPayments(w http.ResponseWriter, r *http.Request) {
	pg := httpx.ParsePagination(r, 20)
	list, total, err := h.svc.AdminList(r.Context(), httpx.QueryString(r, "status"), pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) adminRefunds(w http.ResponseWriter, r *http.Request) {
	pg := httpx.ParsePagination(r, 20)
	list, total, err := h.svc.Refunds(r.Context(), httpx.QueryString(r, "status"), pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) decide(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in struct {
		Decision string `json:"decision"` // approve | reject
		Note     string `json:"note"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if in.Decision != "approve" && in.Decision != "reject" {
		httpx.Error(w, r, apperr.Validation(map[string]string{"decision": "must be approve or reject"}))
		return
	}
	if err := h.svc.DecideRefund(r.Context(), p, id, in.Decision == "approve", in.Note); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}
