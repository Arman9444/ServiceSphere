// Package support implements help-desk tickets (with AI triage, duplicate
// detection and reply drafts) and booking disputes, where an administrator —
// never the AI — decides whether money is refunded.
package support

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/ai/embedding"
	"github.com/Arman9444/ServiceSphere/internal/ai/supportai"
	"github.com/Arman9444/ServiceSphere/internal/audit"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/booking"
	"github.com/Arman9444/ServiceSphere/internal/events"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
)

// Notifier sends in-app (and optionally email) notifications.
type Notifier interface {
	Notify(ctx context.Context, userID uuid.UUID, typ, title, body string, data map[string]any, dedupeKey string, email bool) error
}

// Refunds creates refunds inside the caller's transaction (payment module).
type Refunds interface {
	RequestRefund(ctx context.Context, tx pgx.Tx, bookingID uuid.UUID, amount int64, reason string, actor auth.Principal, autoApprove bool) (uuid.UUID, error)
}

type Service struct {
	pool     *pgxpool.Pool
	log      *slog.Logger
	ai       *supportai.Assistant
	store    *embedding.Store
	notify   Notifier
	refunds  Refunds
	bookings *booking.Service
	policy   func(ctx context.Context, question string) string // RAG lookup for reply drafts (optional)
	briefs   briefCache
}

func NewService(pool *pgxpool.Pool, log *slog.Logger, ai *supportai.Assistant, store *embedding.Store, n Notifier, r Refunds, b *booking.Service) *Service {
	return &Service{pool: pool, log: log, ai: ai, store: store, notify: n, refunds: r, bookings: b}
}

// SetPolicyLookup lets the knowledge base provide policy text for reply drafts.
func (s *Service) SetPolicyLookup(f func(ctx context.Context, question string) string) { s.policy = f }

// ---------- tickets ----------

type Message struct {
	ID         uuid.UUID `json:"id"`
	AuthorRole string    `json:"author_role"`
	AuthorName string    `json:"author_name"`
	Body       string    `json:"body"`
	IsInternal bool      `json:"is_internal"`
	CreatedAt  time.Time `json:"created_at"`
}

type Ticket struct {
	ID            uuid.UUID  `json:"id"`
	Reference     string     `json:"reference"`
	Subject       string     `json:"subject"`
	Status        string     `json:"status"`
	Category      string     `json:"category"`
	Urgency       string     `json:"urgency"`
	Department    string     `json:"department"`
	BookingID     *uuid.UUID `json:"booking_id"`
	RequesterID   uuid.UUID  `json:"requester_id"`
	RequesterName string     `json:"requester_name"`
	AssigneeID    *uuid.UUID `json:"assignee_id"`
	AISummary     string     `json:"ai_summary"`
	AIEngine      string     `json:"ai_engine"`
	DuplicateOf   *uuid.UUID `json:"duplicate_of"`
	LastMessageAt time.Time  `json:"last_message_at"`
	CreatedAt     time.Time  `json:"created_at"`
	Messages      []Message  `json:"messages,omitempty"`
	AI            *TicketAI  `json:"ai,omitempty"` // admin only
}

// TicketAI is the admin-only assistance block.
type TicketAI struct {
	Summary    string      `json:"summary"`
	Engine     string      `json:"engine"`
	Signals    []string    `json:"signals"`
	Duplicates []Duplicate `json:"duplicates"`
}

type Duplicate struct {
	ID         uuid.UUID `json:"id"`
	Reference  string    `json:"reference"`
	Subject    string    `json:"subject"`
	Similarity float64   `json:"similarity"`
}

const selectTicket = `SELECT t.id, t.reference, t.subject, t.status, t.category, t.urgency, t.department, t.booking_id, t.requester_id,
	u.full_name, t.assignee_id, t.ai_summary, t.ai_engine, t.duplicate_of, t.last_message_at, t.created_at
	FROM support_tickets t JOIN users u ON u.id = t.requester_id `

func scanTicket(r pgx.CollectableRow) (Ticket, error) {
	var t Ticket
	err := r.Scan(&t.ID, &t.Reference, &t.Subject, &t.Status, &t.Category, &t.Urgency, &t.Department, &t.BookingID, &t.RequesterID,
		&t.RequesterName, &t.AssigneeID, &t.AISummary, &t.AIEngine, &t.DuplicateOf, &t.LastMessageAt, &t.CreatedAt)
	return t, err
}

const refAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func newReference(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = refAlphabet[int(b[i])%len(refAlphabet)]
	}
	return prefix + "-" + string(b)
}

type CreateTicketInput struct {
	Subject   string     `json:"subject"`
	Body      string     `json:"body"`
	BookingID *uuid.UUID `json:"booking_id"`
}

func (s *Service) duplicateThreshold() float64 {
	if s.store != nil && !strings.HasPrefix(s.store.Embedder().Name(), "local:") {
		return 0.9
	}
	return 0.8
}

// CreateTicket opens a ticket; triage and duplicate detection run before the insert.
func (s *Service) CreateTicket(ctx context.Context, p auth.Principal, in CreateTicketInput) (*Ticket, error) {
	in.Subject, in.Body = strings.TrimSpace(in.Subject), strings.TrimSpace(in.Body)
	v := validate.New()
	v.Len("subject", in.Subject, 3, 200)
	v.Len("body", in.Body, 10, 5000)
	if err := v.Err(); err != nil {
		return nil, err
	}
	bookingCtx := ""
	if in.BookingID != nil {
		var ref, title, status string
		err := s.pool.QueryRow(ctx, `SELECT b.reference, b.service_title, b.status FROM bookings b JOIN provider_profiles pp ON pp.id = b.provider_id
			WHERE b.id = $1 AND (b.customer_id = $2 OR pp.user_id = $2)`, *in.BookingID, p.UserID).Scan(&ref, &title, &status)
		if database.IsNoRows(err) {
			return nil, apperr.Validation(map[string]string{"booking_id": "is not one of your bookings"})
		}
		if err != nil {
			return nil, err
		}
		bookingCtx = fmt.Sprintf("%s, %s, status %s", ref, title, status)
	}
	tri := s.ai.TriageTicket(ctx, in.Subject, in.Body, bookingCtx)
	dup := s.findOwnDuplicate(ctx, p.UserID, in.Subject+"\n"+in.Body)

	var t Ticket
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var id uuid.UUID
		ref := newReference("TK")
		err := tx.QueryRow(ctx, `INSERT INTO support_tickets (reference, requester_id, booking_id, subject, category, urgency, department, ai_summary, ai_engine, duplicate_of)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
			ref, p.UserID, in.BookingID, in.Subject, tri.Category, tri.Urgency, tri.Department, tri.Summary, tri.Engine, dup).Scan(&id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO ticket_messages (ticket_id, author_id, author_role, body) VALUES ($1, $2, $3, $4)`,
			id, p.UserID, string(p.Role), in.Body); err != nil {
			return err
		}
		if err := events.Publish(ctx, tx, events.Event{Type: events.TicketCreated, AggregateType: "ticket", AggregateID: id.String(),
			Payload: map[string]any{"ticket_id": id, "requester_id": p.UserID, "reference": ref, "urgency": tri.Urgency, "category": tri.Category}}); err != nil {
			return err
		}
		t.ID = id
		return nil
	})
	if err != nil {
		return nil, err
	}
	if s.store != nil {
		if _, err := s.store.Upsert(ctx, "ticket", []embedding.Doc{{ID: t.ID, Text: in.Subject + "\n" + in.Body}}); err != nil {
			s.log.Warn("ticket embedding failed", "err", err)
		}
	}
	return s.GetTicket(ctx, p, t.ID)
}

// findOwnDuplicate looks for an open ticket of the same requester that says the same thing.
func (s *Service) findOwnDuplicate(ctx context.Context, userID uuid.UUID, text string) *uuid.UUID {
	if s.store == nil {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT id FROM support_tickets WHERE requester_id = $1 AND status IN ('open', 'pending')
		AND created_at > now() - interval '14 days' AND duplicate_of IS NULL`, userID)
	if err != nil {
		return nil
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil || len(ids) == 0 {
		return nil
	}
	hits, err := s.store.Search(ctx, "ticket", text, 1, ids)
	if err != nil || len(hits) == 0 || hits[0].Score < s.duplicateThreshold() {
		return nil
	}
	return &hits[0].ID
}

func (s *Service) loadTicket(ctx context.Context, id uuid.UUID) (*Ticket, error) {
	rows, err := s.pool.Query(ctx, selectTicket+`WHERE t.id = $1`, id)
	if err != nil {
		return nil, err
	}
	t, err := pgx.CollectExactlyOneRow(rows, scanTicket)
	if database.IsNoRows(err) {
		return nil, apperr.NotFound("ticket")
	}
	return &t, err
}

// GetTicket returns a ticket with messages; internal notes only for admins.
func (s *Service) GetTicket(ctx context.Context, p auth.Principal, id uuid.UUID) (*Ticket, error) {
	t, err := s.loadTicket(ctx, id)
	if err != nil {
		return nil, err
	}
	if !p.IsAdmin() && t.RequesterID != p.UserID {
		return nil, apperr.NotFound("ticket")
	}
	rows, err := s.pool.Query(ctx, `SELECT m.id, m.author_role, u.full_name, m.body, m.is_internal, m.created_at
		FROM ticket_messages m JOIN users u ON u.id = m.author_id WHERE m.ticket_id = $1 AND ($2 OR NOT m.is_internal)
		ORDER BY m.created_at`, id, p.IsAdmin())
	if err != nil {
		return nil, err
	}
	t.Messages, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Message, error) {
		var m Message
		err := r.Scan(&m.ID, &m.AuthorRole, &m.AuthorName, &m.Body, &m.IsInternal, &m.CreatedAt)
		if m.AuthorRole == "admin" {
			m.AuthorName = "ServiceSphere Support" // agents' names are not exposed to customers
		}
		return m, err
	})
	if err != nil {
		return nil, err
	}
	if p.IsAdmin() {
		t.AI = &TicketAI{Summary: t.AISummary, Engine: t.AIEngine, Signals: supportai.BaselineTriage(t.Subject, firstBody(t.Messages)).Signals,
			Duplicates: s.similarTickets(ctx, t)}
	}
	return t, nil
}

func firstBody(ms []Message) string {
	if len(ms) == 0 {
		return ""
	}
	return ms[0].Body
}

// similarTickets finds related tickets across all requesters (admin view).
func (s *Service) similarTickets(ctx context.Context, t *Ticket) []Duplicate {
	out := []Duplicate{}
	if s.store == nil {
		return out
	}
	vec, err := s.store.Vector(ctx, "ticket", t.ID)
	if err != nil {
		return out
	}
	hits, err := s.store.SearchVector(ctx, "ticket", vec, 6, nil)
	if err != nil {
		return out
	}
	floor := s.duplicateThreshold() - 0.1
	for _, h := range hits {
		if h.ID == t.ID || h.Score < floor {
			continue
		}
		if o, err := s.loadTicket(ctx, h.ID); err == nil {
			out = append(out, Duplicate{ID: o.ID, Reference: o.Reference, Subject: o.Subject, Similarity: float64(int(h.Score*100)) / 100})
		}
	}
	return out
}

// ListTickets: the requester's own tickets.
func (s *Service) ListTickets(ctx context.Context, p auth.Principal, status string, pg httpx.Pagination) ([]Ticket, int64, error) {
	return s.listTickets(ctx, `WHERE t.requester_id = $1 AND ($2 = '' OR t.status = $2)`, pg, p.UserID, status)
}

// AdminFilter for the support queue.
type AdminFilter struct {
	Status, Urgency, Category, Department, Q string
}

func (s *Service) AdminTickets(ctx context.Context, f AdminFilter, pg httpx.Pagination) ([]Ticket, int64, error) {
	return s.listTickets(ctx, `WHERE ($1 = '' OR t.status = $1) AND ($2 = '' OR t.urgency = $2) AND ($3 = '' OR t.category = $3)
		AND ($4 = '' OR t.department = $4) AND ($5 = '' OR t.subject ILIKE '%' || $5 || '%' OR t.reference = upper($5) OR u.full_name ILIKE '%' || $5 || '%')`,
		pg, f.Status, f.Urgency, f.Category, f.Department, f.Q)
}

func (s *Service) listTickets(ctx context.Context, where string, pg httpx.Pagination, args ...any) ([]Ticket, int64, error) {
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM support_tickets t JOIN users u ON u.id = t.requester_id `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	n := len(args)
	order := ` ORDER BY CASE t.status WHEN 'open' THEN 0 WHEN 'pending' THEN 1 ELSE 2 END,
		CASE t.urgency WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 ELSE 3 END, t.last_message_at DESC`
	rows, err := s.pool.Query(ctx, selectTicket+where+order+fmt.Sprintf(` LIMIT $%d OFFSET $%d`, n+1, n+2), append(args, pg.Limit(), pg.Offset())...)
	if err != nil {
		return nil, 0, err
	}
	list, err := pgx.CollectRows(rows, scanTicket)
	if list == nil {
		list = []Ticket{}
	}
	return list, total, err
}

// AddMessage appends a message. Requesters reopen; admin replies set "pending" (waiting on customer).
func (s *Service) AddMessage(ctx context.Context, p auth.Principal, id uuid.UUID, body string, internal bool) (*Ticket, error) {
	body = strings.TrimSpace(body)
	v := validate.New()
	v.Len("body", body, 1, 5000)
	if err := v.Err(); err != nil {
		return nil, err
	}
	if internal && !p.IsAdmin() {
		return nil, apperr.Forbidden("Only staff can add internal notes.")
	}
	t, err := s.loadTicket(ctx, id)
	if err != nil {
		return nil, err
	}
	if !p.IsAdmin() && t.RequesterID != p.UserID {
		return nil, apperr.NotFound("ticket")
	}
	if t.Status == "closed" && !p.IsAdmin() {
		return nil, apperr.Conflict("ticket_closed", "This ticket is closed. Please open a new one.")
	}
	err = database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO ticket_messages (ticket_id, author_id, author_role, body, is_internal) VALUES ($1, $2, $3, $4, $5)`,
			id, p.UserID, string(p.Role), body, internal); err != nil {
			return err
		}
		status := t.Status
		switch {
		case internal:
		case p.IsAdmin():
			status = "pending"
		default:
			status = "open"
		}
		_, err := tx.Exec(ctx, `UPDATE support_tickets SET status = $2, last_message_at = now() WHERE id = $1`, id, status)
		return err
	})
	if err != nil {
		return nil, err
	}
	if p.IsAdmin() && !internal {
		_ = s.notify.Notify(ctx, t.RequesterID, "support.reply", "Support replied to "+t.Reference, nlpTruncate(body, 140),
			map[string]any{"ticket_id": id, "link": "/support/" + id.String()}, fmt.Sprintf("ticket-reply:%s:%d", id, time.Now().UnixNano()), true)
	}
	return s.GetTicket(ctx, p, id)
}

type TicketUpdate struct {
	Status     *string    `json:"status"`
	Urgency    *string    `json:"urgency"`
	Category   *string    `json:"category"`
	Department *string    `json:"department"`
	AssigneeID *uuid.UUID `json:"assignee_id"`
	Unassign   bool       `json:"unassign"` // true removes the assignee (assignee_id is then ignored)
}

// UpdateTicket lets staff correct triage, assign and change status.
func (s *Service) UpdateTicket(ctx context.Context, admin auth.Principal, id uuid.UUID, in TicketUpdate) (*Ticket, error) {
	v := validate.New()
	if in.Status != nil {
		v.OneOf("status", *in.Status, "open", "pending", "resolved", "closed")
	}
	if in.Urgency != nil {
		v.OneOf("urgency", *in.Urgency, supportai.Urgencies...)
	}
	if in.Category != nil {
		v.OneOf("category", *in.Category, supportai.Categories...)
	}
	if in.Department != nil {
		v.OneOf("department", *in.Department, supportai.Departments...)
	}
	if err := v.Err(); err != nil {
		return nil, err
	}
	if in.Unassign {
		in.AssigneeID = nil
	}
	if in.AssigneeID != nil {
		var role string
		if err := s.pool.QueryRow(ctx, `SELECT role FROM users WHERE id = $1`, *in.AssigneeID).Scan(&role); err != nil || role != "admin" {
			return nil, apperr.Validation(map[string]string{"assignee_id": "must be an administrator"})
		}
	}
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE support_tickets SET status = coalesce($2, status), urgency = coalesce($3, urgency),
			category = coalesce($4, category), department = coalesce($5, department),
			assignee_id = CASE WHEN $7 THEN NULL ELSE coalesce($6, assignee_id) END WHERE id = $1`,
			id, in.Status, in.Urgency, in.Category, in.Department, in.AssigneeID, in.Unassign)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound("ticket")
		}
		return audit.Write(ctx, tx, audit.Entry{ActorID: admin.UserID, ActorRole: "admin", Action: "ticket.updated", EntityType: "ticket",
			EntityID: id.String(), Metadata: map[string]any{"status": in.Status, "urgency": in.Urgency, "category": in.Category, "department": in.Department,
				"assignee_id": in.AssigneeID, "unassign": in.Unassign}})
	})
	if err != nil {
		return nil, err
	}
	return s.GetTicket(ctx, admin, id)
}

// SuggestReply drafts (never sends) an answer for staff.
func (s *Service) SuggestReply(ctx context.Context, admin auth.Principal, id uuid.UUID) (*supportai.Draft, error) {
	t, err := s.GetTicket(ctx, admin, id)
	if err != nil {
		return nil, err
	}
	var msgs []supportai.Message
	for _, m := range t.Messages {
		if !m.IsInternal {
			msgs = append(msgs, supportai.Message{Role: m.AuthorRole, Body: m.Body})
		}
	}
	policy := ""
	if s.policy != nil {
		policy = s.policy(ctx, t.Subject+" "+firstBody(t.Messages))
	}
	d := s.ai.SuggestReply(ctx, t.Category, t.Subject, msgs, policy)
	return &d, nil
}

func nlpTruncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
