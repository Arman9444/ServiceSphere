package support

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Arman9444/ServiceSphere/internal/ai/supportai"
	"github.com/Arman9444/ServiceSphere/internal/audit"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/booking"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
)

type Dispute struct {
	ID               uuid.UUID        `json:"id"`
	BookingID        uuid.UUID        `json:"booking_id"`
	BookingReference string           `json:"booking_reference"`
	ServiceTitle     string           `json:"service_title"`
	CustomerName     string           `json:"customer_name"`
	ProviderName     string           `json:"provider_name"`
	AmountPaidCents  int64            `json:"amount_paid_cents"`
	Reason           string           `json:"reason"`
	Details          string           `json:"details"`
	Status           string           `json:"status"`
	ResolutionNote   *string          `json:"resolution_note"`
	RefundID         *uuid.UUID       `json:"refund_id"`
	TicketID         *uuid.UUID       `json:"ticket_id"`
	ProviderResponse *string          `json:"provider_response"`
	CreatedAt        time.Time        `json:"created_at"`
	DecidedAt        *time.Time       `json:"decided_at"`
	AIBrief          *supportai.Brief `json:"ai_brief,omitempty"` // admin only

	customerID     uuid.UUID
	providerUserID uuid.UUID
}

const selectDispute = `
	SELECT d.id, d.booking_id, b.reference, b.service_title, cu.full_name, pp.business_name,
	       coalesce((SELECT amount_cents - refunded_cents FROM payments WHERE booking_id = b.id AND status IN ('succeeded', 'partially_refunded')), 0),
	       d.reason, d.details, d.status, d.resolution_note, d.refund_id, d.ticket_id,
	       (SELECT m.body FROM ticket_messages m WHERE m.ticket_id = d.ticket_id AND m.author_role = 'provider' AND NOT m.is_internal
	        ORDER BY m.created_at DESC LIMIT 1),
	       d.created_at, d.decided_at, b.customer_id, pp.user_id
	FROM disputes d
	JOIN bookings b ON b.id = d.booking_id
	JOIN users cu ON cu.id = b.customer_id
	JOIN provider_profiles pp ON pp.id = b.provider_id `

func scanDispute(r pgx.CollectableRow) (Dispute, error) {
	var d Dispute
	err := r.Scan(&d.ID, &d.BookingID, &d.BookingReference, &d.ServiceTitle, &d.CustomerName, &d.ProviderName, &d.AmountPaidCents,
		&d.Reason, &d.Details, &d.Status, &d.ResolutionNote, &d.RefundID, &d.TicketID, &d.ProviderResponse, &d.CreatedAt, &d.DecidedAt,
		&d.customerID, &d.providerUserID)
	return d, err
}

var disputeReasons = []string{"no_show", "poor_quality", "incomplete_work", "overcharged", "damage", "other"}

type OpenDisputeInput struct {
	Reason  string `json:"reason"`
	Details string `json:"details"`
}

// OpenDispute is called by the customer for an in-progress booking or one
// completed within the dispute window. It moves the booking to "disputed"
// and opens a linked support ticket for the conversation.
func (s *Service) OpenDispute(ctx context.Context, p auth.Principal, bookingID uuid.UUID, in OpenDisputeInput) (*Dispute, error) {
	if p.Role != auth.RoleCustomer {
		return nil, apperr.Forbidden("Only the customer can open a dispute.")
	}
	in.Details = strings.TrimSpace(in.Details)
	v := validate.New()
	v.OneOf("reason", in.Reason, disputeReasons...)
	v.Len("details", in.Details, 10, 3000)
	if err := v.Err(); err != nil {
		return nil, err
	}
	var id uuid.UUID
	var providerUser uuid.UUID
	var ref string
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var status string
		var completedAt *time.Time
		var customer uuid.UUID
		err := tx.QueryRow(ctx, `SELECT b.status, b.completed_at, b.customer_id, b.reference, pp.user_id FROM bookings b
			JOIN provider_profiles pp ON pp.id = b.provider_id WHERE b.id = $1 FOR UPDATE OF b`, bookingID).
			Scan(&status, &completedAt, &customer, &ref, &providerUser)
		if database.IsNoRows(err) || (err == nil && customer != p.UserID) {
			return apperr.NotFound("booking")
		}
		if err != nil {
			return err
		}
		switch {
		case status == string(booking.StatusInProgress):
		case status == string(booking.StatusCompleted) && completedAt != nil && time.Since(*completedAt) <= booking.DisputeWindow:
		case status == string(booking.StatusCompleted):
			return apperr.Conflict("dispute_window_closed", "Disputes can be opened up to 7 days after completion. Please contact support instead.")
		default:
			return apperr.Conflict("not_disputable", "Only bookings in progress or recently completed can be disputed.")
		}
		var ticketID uuid.UUID
		subject := "Dispute for booking " + ref
		if err := tx.QueryRow(ctx, `INSERT INTO support_tickets (reference, requester_id, booking_id, subject, category, urgency, department, ai_summary, ai_engine)
			VALUES ($1, $2, $3, $4, 'refund', 'high', 'operations', $5, 'baseline') RETURNING id`,
			newReference("TK"), p.UserID, bookingID, subject, "Dispute ("+strings.ReplaceAll(in.Reason, "_", " ")+"): "+nlpTruncate(in.Details, 200)).Scan(&ticketID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO ticket_messages (ticket_id, author_id, author_role, body) VALUES ($1, $2, 'customer', $3)`,
			ticketID, p.UserID, in.Details); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `INSERT INTO disputes (booking_id, opened_by, ticket_id, reason, details) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			bookingID, p.UserID, ticketID, in.Reason, in.Details).Scan(&id)
		if database.IsUniqueViolation(err) {
			return apperr.Conflict("dispute_exists", "This booking already has an open dispute.")
		}
		if err != nil {
			return err
		}
		return booking.SystemTransition(ctx, s.bookings, tx, bookingID, booking.StatusDisputed, p, "dispute: "+in.Reason)
	})
	if err != nil {
		return nil, err
	}
	_ = s.notify.Notify(ctx, providerUser, "dispute.opened", "Dispute opened on "+ref,
		"The customer opened a dispute. Please respond with your side within 48 hours.",
		map[string]any{"dispute_id": id, "link": "/provider/bookings/" + bookingID.String()}, "dispute-open:"+id.String(), true)
	return s.GetDispute(ctx, p, id)
}

func (s *Service) loadDispute(ctx context.Context, id uuid.UUID) (*Dispute, error) {
	rows, err := s.pool.Query(ctx, selectDispute+`WHERE d.id = $1`, id)
	if err != nil {
		return nil, err
	}
	d, err := pgx.CollectExactlyOneRow(rows, scanDispute)
	if database.IsNoRows(err) {
		return nil, apperr.NotFound("dispute")
	}
	return &d, err
}

// GetDispute: customer, provider of the booking, or admin (admins also get the AI brief).
func (s *Service) GetDispute(ctx context.Context, p auth.Principal, id uuid.UUID) (*Dispute, error) {
	d, err := s.loadDispute(ctx, id)
	if err != nil {
		return nil, err
	}
	if !p.IsAdmin() && p.UserID != d.customerID && p.UserID != d.providerUserID {
		return nil, apperr.NotFound("dispute")
	}
	if p.IsAdmin() {
		brief := s.brief(ctx, d)
		d.AIBrief = &brief
	}
	return d, nil
}

func (s *Service) brief(ctx context.Context, d *Dispute) supportai.Brief {
	f := supportai.DisputeFacts{Reference: d.BookingReference, Service: d.ServiceTitle, Reason: d.Reason, Details: d.Details,
		AmountPaid: fmt.Sprintf("৳%.2f", float64(d.AmountPaidCents)/100)}
	if d.ProviderResponse != nil {
		f.ProviderReply = *d.ProviderResponse
	}
	rows, err := s.pool.Query(ctx, `SELECT h.created_at, coalesce(h.from_status, 'new'), h.to_status, coalesce(h.actor_role, 'system'), coalesce(h.reason, '')
		FROM booking_status_history h WHERE h.booking_id = $1 ORDER BY h.created_at`, d.BookingID)
	if err == nil {
		for rows.Next() {
			var at time.Time
			var from, to, actor, reason string
			if rows.Scan(&at, &from, &to, &actor, &reason) == nil {
				line := fmt.Sprintf("%s %s → %s by %s", at.In(dhaka).Format("2006-01-02 15:04"), from, to, actor)
				if reason != "" {
					line += " (" + nlpTruncate(reason, 80) + ")"
				}
				f.Timeline = append(f.Timeline, line)
			}
		}
		rows.Close()
	}
	var rating float64
	var reviews, disputes90 int
	_ = s.pool.QueryRow(ctx, `SELECT pp.rating_avg::float8, pp.rating_count,
		(SELECT count(*) FROM disputes d2 JOIN bookings b2 ON b2.id = d2.booking_id WHERE b2.provider_id = pp.id AND d2.created_at > now() - interval '90 days')
		FROM bookings b JOIN provider_profiles pp ON pp.id = b.provider_id WHERE b.id = $1`, d.BookingID).Scan(&rating, &reviews, &disputes90)
	f.ProviderStats = fmt.Sprintf("rating %.1f from %d reviews; %d disputes in the last 90 days", rating, reviews, disputes90)
	var cDisputes, cBookings int
	_ = s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM disputes WHERE opened_by = $1), (SELECT count(*) FROM bookings WHERE customer_id = $1)`, d.customerID).
		Scan(&cDisputes, &cBookings)
	f.CustomerStats = fmt.Sprintf("%d bookings, %d disputes opened in total", cBookings, cDisputes)
	// The brief depends only on these facts, so it is generated once per
	// version of them, not on every admin page view (each LLM call costs money).
	raw, _ := json.Marshal(f)
	sum := sha256.Sum256(raw)
	key := hex.EncodeToString(sum[:])
	if b, ok := s.briefs.get(key); ok {
		return b
	}
	b := s.ai.DisputeBrief(ctx, f)
	s.briefs.put(key, b)
	return b
}

// briefCache keeps recent dispute briefs in memory, keyed by a hash of their
// facts. Entries expire after 6 hours; the map is capped.
type briefCache struct {
	mu sync.Mutex
	m  map[string]briefEntry
}

type briefEntry struct {
	b  supportai.Brief
	at time.Time
}

const briefTTL = 6 * time.Hour

func (c *briefCache) get(key string) (supportai.Brief, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok || time.Since(e.at) > briefTTL {
		return supportai.Brief{}, false
	}
	return e.b, true
}

func (c *briefCache) put(key string, b supportai.Brief) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]briefEntry{}
	}
	if len(c.m) >= 500 {
		for k, e := range c.m {
			if time.Since(e.at) > briefTTL || len(c.m) >= 500 {
				delete(c.m, k)
			}
		}
	}
	c.m[key] = briefEntry{b: b, at: time.Now()}
}

var dhaka = func() *time.Location {
	l, err := time.LoadLocation("Asia/Dhaka")
	if err != nil {
		return time.UTC
	}
	return l
}()

// ListDisputes: role-scoped list.
func (s *Service) ListDisputes(ctx context.Context, p auth.Principal, status string, pg httpx.Pagination) ([]Dispute, int64, error) {
	scope := `TRUE`
	switch p.Role {
	case auth.RoleCustomer:
		scope = `b.customer_id = $2`
	case auth.RoleProvider:
		scope = `pp.user_id = $2`
	}
	where := `WHERE ($1 = '' OR d.status = $1) AND ` + scope
	args := []any{status}
	if scope != `TRUE` {
		args = append(args, p.UserID)
	}
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM disputes d JOIN bookings b ON b.id = d.booking_id
		JOIN provider_profiles pp ON pp.id = b.provider_id `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	n := len(args)
	rows, err := s.pool.Query(ctx, selectDispute+where+fmt.Sprintf(` ORDER BY d.created_at DESC LIMIT $%d OFFSET $%d`, n+1, n+2),
		append(args, pg.Limit(), pg.Offset())...)
	if err != nil {
		return nil, 0, err
	}
	list, err := pgx.CollectRows(rows, scanDispute)
	if list == nil {
		list = []Dispute{}
	}
	return list, total, err
}

// ProviderRespond records the provider's side (stored on the linked ticket).
func (s *Service) ProviderRespond(ctx context.Context, p auth.Principal, id uuid.UUID, body string) (*Dispute, error) {
	body = strings.TrimSpace(body)
	v := validate.New()
	v.Len("body", body, 10, 3000)
	if err := v.Err(); err != nil {
		return nil, err
	}
	d, err := s.loadDispute(ctx, id)
	if err != nil {
		return nil, err
	}
	if d.providerUserID != p.UserID {
		return nil, apperr.NotFound("dispute")
	}
	if !strings.HasPrefix(d.Status, "open") && d.Status != "under_review" {
		return nil, apperr.Conflict("dispute_closed", "This dispute is already resolved.")
	}
	if d.TicketID == nil {
		return nil, apperr.Conflict("no_ticket", "This dispute has no conversation thread.")
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO ticket_messages (ticket_id, author_id, author_role, body) VALUES ($1, $2, 'provider', $3)`,
		*d.TicketID, p.UserID, body); err != nil {
		return nil, err
	}
	_, _ = s.pool.Exec(ctx, `UPDATE support_tickets SET last_message_at = now() WHERE id = $1`, *d.TicketID)
	return s.GetDispute(ctx, p, id)
}

// MarkUnderReview signals the parties that an admin is looking at it.
func (s *Service) MarkUnderReview(ctx context.Context, admin auth.Principal, id uuid.UUID) (*Dispute, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE disputes SET status = 'under_review' WHERE id = $1 AND status = 'open'`, id)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		if _, err := s.loadDispute(ctx, id); err != nil {
			return nil, err
		}
		return nil, apperr.Conflict("invalid_state", "Only open disputes can be moved to review.")
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{ActorID: admin.UserID, ActorRole: "admin", Action: "dispute.under_review", EntityType: "dispute", EntityID: id.String()})
	return s.GetDispute(ctx, admin, id)
}

type ResolveInput struct {
	Outcome       string `json:"outcome"` // refund | no_refund
	RefundPercent int    `json:"refund_percent"`
	Note          string `json:"note"`
}

// Resolve is the human decision. A full refund cancels the booking; a partial
// refund or no refund completes it. Refunds go through the payment module
// (approved by this decision) and are executed by the refund job.
func (s *Service) Resolve(ctx context.Context, admin auth.Principal, id uuid.UUID, in ResolveInput) (*Dispute, error) {
	in.Note = strings.TrimSpace(in.Note)
	v := validate.New()
	v.OneOf("outcome", in.Outcome, "refund", "no_refund")
	v.Len("note", in.Note, 5, 2000)
	if in.Outcome == "refund" {
		v.Range("refund_percent", int64(in.RefundPercent), 1, 100)
	}
	if err := v.Err(); err != nil {
		return nil, err
	}
	var d *Dispute
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var status string
		var bookingID uuid.UUID
		var ticketID *uuid.UUID
		err := tx.QueryRow(ctx, `SELECT status, booking_id, ticket_id FROM disputes WHERE id = $1 FOR UPDATE`, id).Scan(&status, &bookingID, &ticketID)
		if database.IsNoRows(err) {
			return apperr.NotFound("dispute")
		}
		if err != nil {
			return err
		}
		if status != "open" && status != "under_review" {
			return apperr.Conflict("already_resolved", "This dispute is already resolved.")
		}
		var refundID *uuid.UUID
		newStatus, bookingTo := "resolved_no_refund", booking.StatusCompleted
		if in.Outcome == "refund" {
			var remaining int64
			err := tx.QueryRow(ctx, `SELECT amount_cents - refunded_cents FROM payments WHERE booking_id = $1 AND status IN ('succeeded', 'partially_refunded') FOR UPDATE`,
				bookingID).Scan(&remaining)
			if database.IsNoRows(err) {
				return apperr.Conflict("no_payment", "This booking has no captured payment to refund.")
			}
			if err != nil {
				return err
			}
			amount := booking.RefundAmount(remaining, in.RefundPercent)
			rid, err := s.refunds.RequestRefund(ctx, tx, bookingID, amount, "Dispute resolution: "+in.Note, admin, true)
			if err != nil {
				return err
			}
			refundID, newStatus = &rid, "resolved_refund"
			if in.RefundPercent == 100 {
				bookingTo = booking.StatusCancelled
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE disputes SET status = $2, resolution_note = $3, refund_id = $4, decided_by = $5, decided_at = now() WHERE id = $1`,
			id, newStatus, in.Note, refundID, admin.UserID); err != nil {
			return err
		}
		if ticketID != nil {
			if _, err := tx.Exec(ctx, `INSERT INTO ticket_messages (ticket_id, author_id, author_role, body) VALUES ($1, $2, 'admin', $3)`,
				*ticketID, admin.UserID, "Dispute decision: "+in.Note); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE support_tickets SET status = 'resolved', last_message_at = now() WHERE id = $1`, *ticketID); err != nil {
				return err
			}
		}
		if err := booking.SystemTransition(ctx, s.bookings, tx, bookingID, bookingTo, admin, "dispute resolved: "+in.Outcome); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{ActorID: admin.UserID, ActorRole: "admin", Action: "dispute.resolved", EntityType: "dispute", EntityID: id.String(),
			Metadata: map[string]any{"outcome": in.Outcome, "refund_percent": in.RefundPercent, "note": in.Note}})
	})
	if err != nil {
		return nil, err
	}
	d, err = s.GetDispute(ctx, admin, id)
	if err != nil {
		return nil, err
	}
	msg := "The dispute was resolved without a refund: " + in.Note
	if in.Outcome == "refund" {
		msg = fmt.Sprintf("The dispute was resolved with a %d%% refund: %s", in.RefundPercent, in.Note)
	}
	links := map[uuid.UUID]string{d.customerID: "/bookings/", d.providerUserID: "/provider/bookings/"}
	for uid, prefix := range links {
		_ = s.notify.Notify(ctx, uid, "dispute.resolved", "Dispute resolved — "+d.BookingReference, msg,
			map[string]any{"dispute_id": id, "booking_id": d.BookingID, "link": prefix + d.BookingID.String()}, "dispute-resolved:"+id.String(), true)
	}
	return d, nil
}
