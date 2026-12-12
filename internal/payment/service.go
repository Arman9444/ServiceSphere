// Package payment handles checkout initiation, webhook processing, refunds,
// reconciliation, invoices and provider earnings.
package payment

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/audit"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/booking"
	"github.com/Arman9444/ServiceSphere/internal/events"
	"github.com/Arman9444/ServiceSphere/internal/jobs"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
)

const (
	JobProcessRefund   = "payment.process_refund"
	JobSandboxWebhook  = "payment.sandbox_webhook"
	JobReconcile       = "payment.reconcile"
	JobProcessDeferred = "payment.process_webhook"
)

type Payment struct {
	ID               uuid.UUID  `json:"id"`
	BookingID        uuid.UUID  `json:"booking_id"`
	BookingReference string     `json:"booking_reference"`
	ServiceTitle     string     `json:"service_title"`
	CustomerID       uuid.UUID  `json:"customer_id"`
	CustomerName     string     `json:"customer_name"`
	ProviderName     string     `json:"provider_name"`
	AmountCents      int64      `json:"amount_cents"`
	Currency         string     `json:"currency"`
	Status           string     `json:"status"`
	Gateway          string     `json:"gateway"`
	CheckoutURL      *string    `json:"checkout_url,omitempty"`
	RefundedCents    int64      `json:"refunded_cents"`
	FailureReason    *string    `json:"failure_reason,omitempty"`
	PaidAt           *time.Time `json:"paid_at"`
	CreatedAt        time.Time  `json:"created_at"`
}

const paymentSelect = `
	SELECT p.id, p.booking_id, b.reference, b.service_title, p.customer_id, u.full_name, pp.business_name, p.amount_cents, p.currency,
	       p.status, p.gateway, p.checkout_url, p.refunded_cents, p.failure_reason, p.paid_at, p.created_at
	FROM payments p JOIN bookings b ON b.id = p.booking_id JOIN users u ON u.id = p.customer_id
	JOIN provider_profiles pp ON pp.id = b.provider_id `

func scanPayment(row pgx.Row) (*Payment, error) {
	var p Payment
	err := row.Scan(&p.ID, &p.BookingID, &p.BookingReference, &p.ServiceTitle, &p.CustomerID, &p.CustomerName, &p.ProviderName,
		&p.AmountCents, &p.Currency, &p.Status, &p.Gateway, &p.CheckoutURL, &p.RefundedCents, &p.FailureReason, &p.PaidAt, &p.CreatedAt)
	if database.IsNoRows(err) {
		return nil, apperr.NotFound("payment")
	}
	return &p, err
}

type Service struct {
	pool      *pgxpool.Pool
	gateway   Gateway
	sandbox   *Sandbox // non-nil when the sandbox gateway is active
	bookings  *booking.Service
	log       *slog.Logger
	publicURL string
	apiURL    string
	http      *http.Client
}

func NewService(pool *pgxpool.Pool, gw Gateway, bookings *booking.Service, log *slog.Logger, publicURL, apiURL string) *Service {
	s := &Service{pool: pool, gateway: gw, bookings: bookings, log: log, publicURL: publicURL, apiURL: apiURL,
		http: &http.Client{Timeout: 15 * time.Second}}
	if sb, ok := gw.(*Sandbox); ok {
		s.sandbox = sb
	}
	return s
}

func (s *Service) GatewayName() string { return s.gateway.Name() }

// Initiate starts (or resumes) payment for an accepted booking.
func (s *Service) Initiate(ctx context.Context, p auth.Principal, bookingID uuid.UUID) (*Payment, error) {
	var payID uuid.UUID
	var amount int64
	var currency, title, ref string
	var existing bool
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var status string
		var customer uuid.UUID
		err := tx.QueryRow(ctx, `SELECT customer_id, status, price_cents, currency, service_title, reference FROM bookings WHERE id = $1 FOR UPDATE`, bookingID).
			Scan(&customer, &status, &amount, &currency, &title, &ref)
		if database.IsNoRows(err) || (err == nil && customer != p.UserID) {
			return apperr.NotFound("booking")
		}
		if err != nil {
			return err
		}
		if status != string(booking.StatusAccepted) {
			return apperr.Conflict("not_payable", "Only bookings accepted by the provider can be paid.")
		}
		if amount <= 0 {
			return apperr.Conflict("free_booking", "This booking has no amount to pay.")
		}
		// Resume an open checkout instead of creating a second one.
		err = tx.QueryRow(ctx, `SELECT id FROM payments WHERE booking_id = $1 AND status = 'pending' AND checkout_url IS NOT NULL`, bookingID).Scan(&payID)
		if err == nil {
			existing = true
			return nil
		}
		if !database.IsNoRows(err) {
			return err
		}
		err = tx.QueryRow(ctx, `INSERT INTO payments (booking_id, customer_id, amount_cents, currency, status, gateway)
			VALUES ($1, $2, $3, $4, 'pending', $5) RETURNING id`, bookingID, p.UserID, amount, currency, s.gateway.Name()).Scan(&payID)
		if database.IsUniqueViolation(err) {
			return apperr.Conflict("already_paid", "This booking already has a payment.")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if existing {
		return s.Get(ctx, p, payID)
	}
	// Call the PSP outside the transaction: never hold row locks during network I/O.
	sess, err := s.gateway.CreateCheckout(ctx, CheckoutRequest{
		PaymentID: payID.String(), AmountCents: amount, Currency: currency, Description: fmt.Sprintf("%s (%s)", title, ref),
		SuccessURL: s.publicURL + "/bookings/" + bookingID.String() + "?payment=success",
		CancelURL:  s.publicURL + "/bookings/" + bookingID.String() + "?payment=cancelled",
	})
	if err != nil {
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE payments SET status = 'failed', failure_reason = 'gateway_unavailable' WHERE id = $1`, payID)
		s.log.Error("create checkout failed", "payment_id", payID, "err", err)
		return nil, apperr.Unavailable("gateway_unavailable", "The payment provider is unavailable. Please try again shortly.")
	}
	if _, err := s.pool.Exec(ctx, `UPDATE payments SET gateway_session_id = $2, checkout_url = $3 WHERE id = $1`, payID, sess.SessionID, sess.URL); err != nil {
		return nil, err
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{ActorID: p.UserID, ActorRole: string(p.Role), Action: "payment.initiated", EntityType: "payment", EntityID: payID.String()})
	return s.Get(ctx, p, payID)
}

func (s *Service) Get(ctx context.Context, p auth.Principal, id uuid.UUID) (*Payment, error) {
	pay, err := scanPayment(s.pool.QueryRow(ctx, paymentSelect+`WHERE p.id = $1`, id))
	if err != nil {
		return nil, err
	}
	if !p.IsAdmin() && pay.CustomerID != p.UserID {
		return nil, apperr.NotFound("payment")
	}
	return pay, nil
}

func (s *Service) ListMine(ctx context.Context, p auth.Principal, pg httpx.Pagination) ([]Payment, int64, error) {
	return s.list(ctx, &p.UserID, "", pg)
}

func (s *Service) AdminList(ctx context.Context, status string, pg httpx.Pagination) ([]Payment, int64, error) {
	return s.list(ctx, nil, status, pg)
}

func (s *Service) list(ctx context.Context, customer *uuid.UUID, status string, pg httpx.Pagination) ([]Payment, int64, error) {
	const where = `WHERE ($1::uuid IS NULL OR p.customer_id = $1) AND ($2 = '' OR p.status = $2)`
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM payments p `+where, customer, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, paymentSelect+where+` ORDER BY p.created_at DESC, p.id LIMIT $3 OFFSET $4`, customer, status, pg.Limit(), pg.Offset())
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Payment{}
	for rows.Next() {
		pay, err := scanPayment(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *pay)
	}
	return out, total, rows.Err()
}

// ---------- webhooks ----------

// HandleWebhook verifies, deduplicates and applies a gateway event.
// Returning nil tells the gateway "received" (HTTP 200) so it stops retrying.
func (s *Service) HandleWebhook(ctx context.Context, gatewayName string, header http.Header, body []byte) error {
	if gatewayName != s.gateway.Name() {
		return apperr.NotFound("gateway")
	}
	ev, err := s.gateway.ParseWebhook(header, body)
	if err != nil {
		s.log.Warn("webhook rejected", "gateway", gatewayName, "err", err)
		return apperr.New(apperr.KindUnauthorized, "invalid_signature", "Webhook signature verification failed.")
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO webhook_events (gateway, event_id, event_type, payload) VALUES ($1, $2, $3, $4)
		ON CONFLICT (gateway, event_id) DO NOTHING`, gatewayName, ev.ID, ev.Type, body)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var processed *time.Time
		_ = s.pool.QueryRow(ctx, `SELECT processed_at FROM webhook_events WHERE gateway = $1 AND event_id = $2`, gatewayName, ev.ID).Scan(&processed)
		if processed != nil {
			return nil // duplicate delivery of an already-applied event
		}
	}
	if ev.Outcome == "" {
		_, _ = s.pool.Exec(ctx, `UPDATE webhook_events SET processed_at = now() WHERE gateway = $1 AND event_id = $2`, gatewayName, ev.ID)
		return nil
	}
	if err := s.applyOutcome(ctx, ev.SessionID, ev.Outcome, ev.GatewayPaymentID, "webhook "+ev.ID); err != nil {
		if jobs.IsPermanent(err) {
			// A correctly signed event we can never apply (e.g. a session this
			// deployment did not create). Retrying cannot help, so record it,
			// acknowledge it and leave it for reconciliation/ops to inspect.
			s.log.Warn("webhook ignored", "gateway", gatewayName, "event_id", ev.ID, "err", err)
			_, _ = s.pool.Exec(ctx, `UPDATE webhook_events SET processed_at = now(), error = $3 WHERE gateway = $1 AND event_id = $2`, gatewayName, ev.ID, err.Error())
			return nil
		}
		_, _ = s.pool.Exec(ctx, `UPDATE webhook_events SET error = $3 WHERE gateway = $1 AND event_id = $2`, gatewayName, ev.ID, err.Error())
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE webhook_events SET processed_at = now(), error = NULL WHERE gateway = $1 AND event_id = $2`, gatewayName, ev.ID)
	return err
}

// applyOutcome moves a pending payment to succeeded/failed exactly once and
// confirms the booking. Shared by webhooks and reconciliation.
func (s *Service) applyOutcome(ctx context.Context, sessionID, outcome, gatewayPaymentID, source string) error {
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var payID, bookingID, customerID uuid.UUID
		var status string
		var amount int64
		err := tx.QueryRow(ctx, `SELECT id, booking_id, customer_id, status, amount_cents FROM payments
			WHERE gateway = $1 AND gateway_session_id = $2 FOR UPDATE`, s.gateway.Name(), sessionID).Scan(&payID, &bookingID, &customerID, &status, &amount)
		if database.IsNoRows(err) {
			return jobs.Permanent(fmt.Errorf("no payment for session %s", sessionID))
		}
		if err != nil {
			return err
		}
		if status != "pending" {
			return nil // already applied (idempotent)
		}
		if outcome == "failed" {
			if _, err := tx.Exec(ctx, `UPDATE payments SET status = 'failed', failure_reason = 'declined' WHERE id = $1`, payID); err != nil {
				return err
			}
			return events.Publish(ctx, tx, events.Event{Type: events.PaymentFailed, AggregateType: "payment", AggregateID: payID.String(),
				Payload: map[string]any{"payment_id": payID, "booking_id": bookingID, "customer_id": customerID}})
		}
		if _, err := tx.Exec(ctx, `UPDATE payments SET status = 'succeeded', paid_at = now(), gateway_payment_id = $2 WHERE id = $1`, payID, gatewayPaymentID); err != nil {
			return err
		}
		if err := events.Publish(ctx, tx, events.Event{Type: events.PaymentSucceeded, AggregateType: "payment", AggregateID: payID.String(),
			Payload: map[string]any{"payment_id": payID, "booking_id": bookingID, "customer_id": customerID, "amount_cents": amount}}); err != nil {
			return err
		}
		if err := audit.Write(ctx, tx, audit.Entry{ActorRole: "system", Action: "payment.succeeded", EntityType: "payment", EntityID: payID.String(),
			Metadata: map[string]any{"source": source}}); err != nil {
			return err
		}
		err = booking.SystemTransition(ctx, s.bookings, tx, bookingID, booking.StatusConfirmed, auth.SystemPrincipal, "payment succeeded")
		if apperr.IsKind(err, apperr.KindConflict) {
			// Paid after the booking expired or was cancelled: give the money back automatically.
			s.log.Warn("payment for non-confirmable booking; refunding", "booking_id", bookingID)
			return s.createRefund(ctx, tx, payID, bookingID, amount, "approved", "late_payment_auto_refund",
				"Payment arrived after the booking was no longer active", auth.SystemPrincipal)
		}
		return err
	})
}

// ---------- refunds ----------

type Refund struct {
	ID               uuid.UUID  `json:"id"`
	PaymentID        uuid.UUID  `json:"payment_id"`
	BookingID        uuid.UUID  `json:"booking_id"`
	BookingReference string     `json:"booking_reference"`
	CustomerName     string     `json:"customer_name"`
	AmountCents      int64      `json:"amount_cents"`
	Status           string     `json:"status"`
	Reason           string     `json:"reason"`
	Policy           string     `json:"policy"`
	DecisionNote     *string    `json:"decision_note"`
	DecidedAt        *time.Time `json:"decided_at"`
	FailureReason    *string    `json:"failure_reason"`
	CreatedAt        time.Time  `json:"created_at"`
}

// RefundForBooking implements booking.Refunder (policy refunds on cancellation).
func (s *Service) RefundForBooking(ctx context.Context, tx pgx.Tx, bookingID uuid.UUID, percent int, policy, reason string, actor auth.Principal) error {
	var payID uuid.UUID
	var amount, refunded int64
	err := tx.QueryRow(ctx, `SELECT id, amount_cents, refunded_cents FROM payments WHERE booking_id = $1 AND status IN ('succeeded', 'partially_refunded') FOR UPDATE`,
		bookingID).Scan(&payID, &amount, &refunded)
	if database.IsNoRows(err) {
		return nil // nothing captured
	}
	if err != nil {
		return err
	}
	value := min(booking.RefundAmount(amount, percent), amount-refunded)
	if value <= 0 {
		return nil
	}
	if reason == "" {
		reason = "Booking cancelled"
	}
	return s.createRefund(ctx, tx, payID, bookingID, value, "approved", policy, reason, actor)
}

// createRefund inserts a refund; approved refunds are executed by a background job.
func (s *Service) createRefund(ctx context.Context, tx pgx.Tx, payID, bookingID uuid.UUID, amount int64, status, policy, reason string, actor auth.Principal) error {
	var pending int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(sum(amount_cents), 0) FROM refunds WHERE payment_id = $1 AND status IN ('requested','approved','processing')`, payID).Scan(&pending); err != nil {
		return err
	}
	var paid, refunded int64
	if err := tx.QueryRow(ctx, `SELECT amount_cents, refunded_cents FROM payments WHERE id = $1`, payID).Scan(&paid, &refunded); err != nil {
		return err
	}
	if amount > paid-refunded-pending {
		return apperr.Conflict("refund_exceeds_payment", "Refund exceeds the refundable amount.")
	}
	var requester *uuid.UUID
	if actor.UserID != uuid.Nil {
		requester = &actor.UserID
	}
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO refunds (payment_id, booking_id, amount_cents, status, reason, policy, requested_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, payID, bookingID, amount, status, reason, policy, requester).Scan(&id); err != nil {
		return err
	}
	if status == "approved" {
		if err := jobs.Enqueue(ctx, tx, JobProcessRefund, map[string]string{"refund_id": id.String()}, jobs.Options{DedupeKey: "refund:" + id.String(), MaxAttempts: 8}); err != nil {
			return err
		}
	}
	return audit.Write(ctx, tx, audit.Entry{ActorID: actor.UserID, ActorRole: string(actorRole(actor)), Action: "refund.created", EntityType: "refund",
		EntityID: id.String(), Metadata: map[string]any{"amount_cents": amount, "policy": policy, "status": status}})
}

func actorRole(p auth.Principal) auth.Role {
	if p.Role == "" {
		return "system"
	}
	return p.Role
}

// RequestRefund lets an admin record a refund that still needs approval (e.g. from a dispute).
func (s *Service) RequestRefund(ctx context.Context, tx pgx.Tx, bookingID uuid.UUID, amount int64, reason string, actor auth.Principal, autoApprove bool) (uuid.UUID, error) {
	var payID uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM payments WHERE booking_id = $1 AND status IN ('succeeded','partially_refunded')`, bookingID).Scan(&payID)
	if database.IsNoRows(err) {
		return uuid.Nil, apperr.Conflict("no_payment", "This booking has no captured payment to refund.")
	}
	if err != nil {
		return uuid.Nil, err
	}
	status := "requested"
	if autoApprove {
		status = "approved"
	}
	if err := s.createRefund(ctx, tx, payID, bookingID, amount, status, "dispute_resolution", reason, actor); err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = tx.QueryRow(ctx, `SELECT id FROM refunds WHERE payment_id = $1 ORDER BY created_at DESC LIMIT 1`, payID).Scan(&id)
	return id, err
}

// ProcessRefundJob executes an approved refund at the gateway.
func (s *Service) ProcessRefundJob(ctx context.Context, job jobs.Job) error {
	var in struct {
		RefundID uuid.UUID `json:"refund_id"`
	}
	if err := job.Decode(&in); err != nil {
		return jobs.Permanent(err)
	}
	var payID, bookingID, customerID uuid.UUID
	var amount int64
	var status, sessionID, gwPaymentID string
	err := s.pool.QueryRow(ctx, `SELECT r.payment_id, r.booking_id, p.customer_id, r.amount_cents, r.status, coalesce(p.gateway_session_id, ''), coalesce(p.gateway_payment_id, '')
		FROM refunds r JOIN payments p ON p.id = r.payment_id WHERE r.id = $1`, in.RefundID).
		Scan(&payID, &bookingID, &customerID, &amount, &status, &sessionID, &gwPaymentID)
	if database.IsNoRows(err) {
		return jobs.Permanent(fmt.Errorf("refund %s not found", in.RefundID))
	}
	if err != nil {
		return err
	}
	if status != "approved" && status != "processing" {
		return nil
	}
	_, _ = s.pool.Exec(ctx, `UPDATE refunds SET status = 'processing' WHERE id = $1 AND status = 'approved'`, in.RefundID)

	gwRefundID, gwErr := s.gateway.Refund(ctx, RefundRequest{SessionID: sessionID, GatewayPaymentID: gwPaymentID, AmountCents: amount, IdempotencyKey: "refund-" + in.RefundID.String()})
	if gwErr != nil {
		if job.Attempts >= job.MaxAttempts {
			_, _ = s.pool.Exec(ctx, `UPDATE refunds SET status = 'failed', failure_reason = $2 WHERE id = $1`, in.RefundID, gwErr.Error())
		}
		return gwErr
	}
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE refunds SET status = 'succeeded', gateway_refund_id = $2 WHERE id = $1 AND status = 'processing'`, in.RefundID, gwRefundID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE payments SET refunded_cents = refunded_cents + $2,
			status = CASE WHEN refunded_cents + $2 >= amount_cents THEN 'refunded' ELSE 'partially_refunded' END WHERE id = $1`, payID, amount); err != nil {
			return err
		}
		return events.Publish(ctx, tx, events.Event{Type: events.RefundUpdated, AggregateType: "refund", AggregateID: in.RefundID.String(),
			Payload: map[string]any{"refund_id": in.RefundID, "booking_id": bookingID, "customer_id": customerID, "status": "succeeded", "amount_cents": amount}})
	})
}

func (s *Service) Refunds(ctx context.Context, status string, pg httpx.Pagination) ([]Refund, int64, error) {
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM refunds WHERE $1 = '' OR status = $1`, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT r.id, r.payment_id, r.booking_id, b.reference, u.full_name, r.amount_cents, r.status, r.reason, r.policy,
		r.decision_note, r.decided_at, r.failure_reason, r.created_at
		FROM refunds r JOIN bookings b ON b.id = r.booking_id JOIN users u ON u.id = b.customer_id
		WHERE $1 = '' OR r.status = $1 ORDER BY r.created_at DESC LIMIT $2 OFFSET $3`, status, pg.Limit(), pg.Offset())
	if err != nil {
		return nil, 0, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Refund, error) {
		var x Refund
		err := r.Scan(&x.ID, &x.PaymentID, &x.BookingID, &x.BookingReference, &x.CustomerName, &x.AmountCents, &x.Status, &x.Reason, &x.Policy,
			&x.DecisionNote, &x.DecidedAt, &x.FailureReason, &x.CreatedAt)
		return x, err
	})
	return list, total, err
}

// DecideRefund is the human approval step for refunds that are not covered by policy.
func (s *Service) DecideRefund(ctx context.Context, admin auth.Principal, id uuid.UUID, approve bool, note string) error {
	v := validate.New()
	v.Len("note", note, 3, 1000)
	if err := v.Err(); err != nil {
		return err
	}
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		status := "rejected"
		if approve {
			status = "approved"
		}
		var bookingID, customerID uuid.UUID
		var amount int64
		err := tx.QueryRow(ctx, `UPDATE refunds r SET status = $2, decided_by = $3, decision_note = $4, decided_at = now()
			FROM bookings b WHERE r.id = $1 AND r.status = 'requested' AND b.id = r.booking_id
			RETURNING r.booking_id, b.customer_id, r.amount_cents`, id, status, admin.UserID, note).Scan(&bookingID, &customerID, &amount)
		if database.IsNoRows(err) {
			return apperr.Conflict("not_pending", "This refund is not awaiting a decision.")
		}
		if err != nil {
			return err
		}
		if approve {
			if err := jobs.Enqueue(ctx, tx, JobProcessRefund, map[string]string{"refund_id": id.String()}, jobs.Options{DedupeKey: "refund:" + id.String(), MaxAttempts: 8}); err != nil {
				return err
			}
		} else if err := events.Publish(ctx, tx, events.Event{Type: events.RefundUpdated, AggregateType: "refund", AggregateID: id.String(),
			Payload: map[string]any{"refund_id": id, "booking_id": bookingID, "customer_id": customerID, "status": "rejected", "amount_cents": amount}}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{ActorID: admin.UserID, ActorRole: "admin", Action: "refund." + status, EntityType: "refund", EntityID: id.String(),
			Metadata: map[string]any{"note": note}})
	})
}

// ---------- sandbox & reconciliation jobs ----------

// SandboxComplete is called from the sandbox hosted checkout page.
func (s *Service) SandboxComplete(ctx context.Context, p auth.Principal, sessionID string, succeed bool) error {
	if s.sandbox == nil {
		return apperr.NotFound("sandbox")
	}
	var owner uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT customer_id FROM payments WHERE gateway = 'sandbox' AND gateway_session_id = $1`, sessionID).Scan(&owner)
	if database.IsNoRows(err) || (err == nil && owner != p.UserID) {
		return apperr.NotFound("checkout session")
	}
	if err != nil {
		return err
	}
	body, sig, err := s.sandbox.Complete(ctx, sessionID, succeed)
	if err != nil {
		return err
	}
	// The PSP delivers the webhook asynchronously, exactly like a real gateway.
	return jobs.Enqueue(ctx, s.pool, JobSandboxWebhook, map[string]string{"body": string(body), "signature": sig}, jobs.Options{MaxAttempts: 10})
}

func (s *Service) SandboxSession(ctx context.Context, p auth.Principal, id string) (*SandboxSession, error) {
	if s.sandbox == nil {
		return nil, apperr.NotFound("sandbox")
	}
	ss, err := s.sandbox.Session(ctx, id)
	if err != nil {
		return nil, err
	}
	var owner uuid.UUID
	if err := s.pool.QueryRow(ctx, `SELECT customer_id FROM payments WHERE id::text = $1`, ss.PaymentID).Scan(&owner); err != nil || owner != p.UserID {
		return nil, apperr.NotFound("checkout session")
	}
	return ss, nil
}

// DeliverSandboxWebhookJob POSTs the signed event to our own webhook endpoint over HTTP.
func (s *Service) DeliverSandboxWebhookJob(ctx context.Context, job jobs.Job) error {
	var in struct{ Body, Signature string }
	if err := job.Decode(&in); err != nil {
		return jobs.Permanent(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.apiURL+"/api/v1/webhooks/payments/sandbox", bytes.NewReader([]byte(in.Body)))
	if err != nil {
		return jobs.Permanent(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Sandbox-Signature", in.Signature)
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook endpoint returned %d", resp.StatusCode)
	}
	return nil
}

// ReconcileJob asks the gateway about payments stuck in "pending" (e.g. a
// webhook was lost) and expires abandoned checkouts.
func (s *Service) ReconcileJob(ctx context.Context, _ jobs.Job) error {
	rows, err := s.pool.Query(ctx, `SELECT gateway_session_id, created_at FROM payments WHERE status = 'pending' AND gateway = $1
		AND gateway_session_id IS NOT NULL AND created_at < now() - interval '10 minutes' LIMIT 100`, s.gateway.Name())
	if err != nil {
		return err
	}
	type pend struct {
		session string
		created time.Time
	}
	var list []pend
	for rows.Next() {
		var p pend
		if err := rows.Scan(&p.session, &p.created); err == nil {
			list = append(list, p)
		}
	}
	rows.Close()
	var errs []error
	for _, p := range list {
		st, err := s.gateway.FetchStatus(ctx, p.session)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		switch {
		case st.Paid:
			errs = append(errs, s.applyOutcome(ctx, p.session, "succeeded", st.GatewayPaymentID, "reconciliation"))
		case st.Failed || time.Since(p.created) > 24*time.Hour:
			_, err := s.pool.Exec(ctx, `UPDATE payments SET status = 'cancelled', failure_reason = 'abandoned' WHERE gateway_session_id = $1 AND status = 'pending'`, p.session)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ---------- invoices & earnings ----------

type Invoice struct {
	Number         string     `json:"number"`
	BookingID      uuid.UUID  `json:"booking_id"`
	IssuedAt       time.Time  `json:"issued_at"`
	CustomerName   string     `json:"customer_name"`
	CustomerEmail  string     `json:"customer_email"`
	ProviderName   string     `json:"provider_name"`
	ServiceTitle   string     `json:"service_title"`
	ScheduledFor   time.Time  `json:"scheduled_for"`
	Currency       string     `json:"currency"`
	SubtotalCents  int64      `json:"subtotal_cents"`
	PlatformFee    int64      `json:"platform_fee_cents"`
	PaidCents      int64      `json:"paid_cents"`
	RefundedCents  int64      `json:"refunded_cents"`
	PaymentStatus  string     `json:"payment_status"`
	PaidAt         *time.Time `json:"paid_at"`
	PaymentGateway string     `json:"payment_gateway"`
}

func (s *Service) Invoice(ctx context.Context, p auth.Principal, bookingID uuid.UUID) (*Invoice, error) {
	var inv Invoice
	var customerID, providerUser uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT b.reference, b.id, coalesce(pay.paid_at, b.created_at), u.full_name, u.email, pp.business_name, b.service_title,
		b.starts_at, b.currency, b.price_cents, b.platform_fee_cents, coalesce(pay.amount_cents, 0), coalesce(pay.refunded_cents, 0),
		coalesce(pay.status, 'unpaid'), pay.paid_at, coalesce(pay.gateway, ''), b.customer_id, pp.user_id
		FROM bookings b JOIN users u ON u.id = b.customer_id JOIN provider_profiles pp ON pp.id = b.provider_id
		LEFT JOIN LATERAL (SELECT * FROM payments x WHERE x.booking_id = b.id AND x.status IN ('succeeded','refunded','partially_refunded')
		                   ORDER BY x.created_at DESC LIMIT 1) pay ON TRUE
		WHERE b.id = $1`, bookingID).Scan(&inv.Number, &inv.BookingID, &inv.IssuedAt, &inv.CustomerName, &inv.CustomerEmail, &inv.ProviderName,
		&inv.ServiceTitle, &inv.ScheduledFor, &inv.Currency, &inv.SubtotalCents, &inv.PlatformFee, &inv.PaidCents, &inv.RefundedCents,
		&inv.PaymentStatus, &inv.PaidAt, &inv.PaymentGateway, &customerID, &providerUser)
	if database.IsNoRows(err) {
		return nil, apperr.NotFound("booking")
	}
	if err != nil {
		return nil, err
	}
	if !p.IsAdmin() && p.UserID != customerID && p.UserID != providerUser {
		return nil, apperr.NotFound("booking")
	}
	if p.UserID == providerUser {
		inv.CustomerEmail = "" // providers do not need the customer's email
	}
	inv.Number = "INV-" + inv.Number
	return &inv, nil
}

type Earnings struct {
	Currency          string    `json:"currency"`
	GrossCents        int64     `json:"gross_cents"`
	PlatformFeesCents int64     `json:"platform_fees_cents"`
	RefundedCents     int64     `json:"refunded_cents"`
	NetCents          int64     `json:"net_cents"`
	PendingCents      int64     `json:"pending_cents"` // confirmed but not yet completed
	Transactions      []Payment `json:"transactions"`
}

// ProviderEarnings: net = gross - platform fee share - refunds. Fees are proportionally reduced by refunds.
func (s *Service) ProviderEarnings(ctx context.Context, p auth.Principal) (*Earnings, error) {
	e := &Earnings{Currency: "BDT"}
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(sum(pay.amount_cents), 0), coalesce(sum(b.platform_fee_cents * (pay.amount_cents - pay.refunded_cents) / pay.amount_cents), 0),
		       coalesce(sum(pay.refunded_cents), 0),
		       coalesce(sum(pay.amount_cents - pay.refunded_cents) FILTER (WHERE b.status IN ('confirmed','in_progress')), 0)
		FROM payments pay JOIN bookings b ON b.id = pay.booking_id JOIN provider_profiles pp ON pp.id = b.provider_id
		WHERE pp.user_id = $1 AND pay.status IN ('succeeded','refunded','partially_refunded')`, p.UserID).
		Scan(&e.GrossCents, &e.PlatformFeesCents, &e.RefundedCents, &e.PendingCents)
	if err != nil {
		return nil, err
	}
	e.NetCents = e.GrossCents - e.RefundedCents - e.PlatformFeesCents
	rows, err := s.pool.Query(ctx, paymentSelect+`WHERE pp.user_id = $1 AND p.status IN ('succeeded','refunded','partially_refunded') ORDER BY p.created_at DESC LIMIT 50`, p.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	e.Transactions = []Payment{}
	for rows.Next() {
		pay, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		pay.CheckoutURL = nil
		e.Transactions = append(e.Transactions, *pay)
	}
	return e, rows.Err()
}
