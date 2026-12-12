// Package assistant is the customer-facing conversational assistant
// (AI feature 1) and the intelligent booking assistant (feature 5).
//
// Two engines share the same tools and the same deterministic booking engine:
//
//   - LLM engine: the model chooses tools through internal/ai/agent, which
//     validates arguments, enforces limits and audits every call.
//   - Baseline engine: a rule-based dialogue manager (intents, date parsing,
//     conversation state) used when no model is configured or it fails.
//
// Neither engine can change data on its own. create_booking and cancel_booking
// only create a *pending action*; the booking is made or cancelled when the
// customer presses Confirm, and the booking service re-validates everything
// at that moment (ADR-018).
package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/ai/agent"
	"github.com/Arman9444/ServiceSphere/internal/ai/llm"
	"github.com/Arman9444/ServiceSphere/internal/ai/nlp"
	"github.com/Arman9444/ServiceSphere/internal/ai/rag"
	"github.com/Arman9444/ServiceSphere/internal/audit"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/booking"
	"github.com/Arman9444/ServiceSphere/internal/catalog"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
	"github.com/Arman9444/ServiceSphere/internal/provider"
	"github.com/Arman9444/ServiceSphere/internal/recommendation"
	"github.com/Arman9444/ServiceSphere/internal/search"
)

// ActionTTL is how long a proposed booking/cancellation waits for confirmation.
const ActionTTL = 15 * time.Minute

// Deps are the modules the assistant's tools call. The assistant never
// queries their tables directly for writes.
type Deps struct {
	Search    *search.Service
	Recs      *recommendation.Service
	Bookings  *booking.Service
	Catalog   *catalog.Service
	Providers *provider.Service
	Knowledge *rag.Service
}

type Service struct {
	pool   *pgxpool.Pool
	log    *slog.Logger
	ai     *llm.Router
	runner *agent.Runner
	d      Deps
	now    func() time.Time
}

func NewService(pool *pgxpool.Pool, log *slog.Logger, ai *llm.Router, d Deps) *Service {
	return &Service{
		pool: pool, log: log, ai: ai, d: d, now: time.Now,
		runner: &agent.Runner{Router: ai, Pool: pool, Log: log, MaxSteps: 5, MaxCallsPerStep: 3},
	}
}

// SetClock is used by tests.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// ---------- types ----------

// Card is structured data the UI renders next to the reply (always real API objects).
type Card struct {
	Type string `json:"type"` // services | providers | slots | booking | bookings | comparison | citations
	Data any    `json:"data"`
}

// Action is a proposed change awaiting the customer's confirmation.
type Action struct {
	ID        uuid.UUID      `json:"id"`
	Kind      string         `json:"kind"` // create_booking | cancel_booking
	Summary   string         `json:"summary"`
	Params    map[string]any `json:"params"`
	Status    string         `json:"status"`
	ExpiresAt time.Time      `json:"expires_at"`
}

// Message is one stored chat message.
type Message struct {
	ID        uuid.UUID `json:"id"`
	Role      string    `json:"role"`
	Content   string    `json:"content"`
	Cards     []Card    `json:"cards"`
	Actions   []Action  `json:"actions"`
	Engine    string    `json:"engine,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Conversation is a chat thread owned by one user.
type Conversation struct {
	ID        uuid.UUID  `json:"id"`
	Title     string     `json:"title"`
	Language  string     `json:"language"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	Messages  []Message  `json:"messages,omitempty"`
	LastAt    *time.Time `json:"last_message_at,omitempty"`
}

// state is remembered across turns so "the second one" or "4pm" make sense.
type state struct {
	Services  []uuid.UUID `json:"services,omitempty"`   // last list shown, in order
	ServiceID *uuid.UUID  `json:"service_id,omitempty"` // service in focus
	Date      string      `json:"date,omitempty"`       // YYYY-MM-DD in provider time
	Hour      int         `json:"hour"`
	Minute    int         `json:"minute"`
	HasTime   bool        `json:"has_time,omitempty"`
	DayPart   string      `json:"day_part,omitempty"`
	Slots     []time.Time `json:"slots,omitempty"` // last slots shown, in order
	Bookings  []uuid.UUID `json:"bookings,omitempty"`
	Providers []uuid.UUID `json:"providers,omitempty"`
	Goal      string      `json:"goal,omitempty"` // book | availability | cancel — the open question
}

// ---------- conversations ----------

func (s *Service) requireCustomer(p auth.Principal) error {
	if !p.IsCustomer() {
		return apperr.Forbidden("The booking assistant is available to customer accounts.")
	}
	return nil
}

func (s *Service) CreateConversation(ctx context.Context, p auth.Principal, title string) (*Conversation, error) {
	if err := s.requireCustomer(p); err != nil {
		return nil, err
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "New conversation"
	}
	title = nlp.Truncate(title, 80)
	var c Conversation
	err := s.pool.QueryRow(ctx, `INSERT INTO conversations (user_id, title) VALUES ($1, $2)
		RETURNING id, title, language, created_at, updated_at`, p.UserID, title).
		Scan(&c.ID, &c.Title, &c.Language, &c.CreatedAt, &c.UpdatedAt)
	return &c, err
}

func (s *Service) ListConversations(ctx context.Context, p auth.Principal, pg httpx.Pagination) ([]Conversation, int64, error) {
	if err := s.requireCustomer(p); err != nil {
		return nil, 0, err
	}
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE user_id = $1`, p.UserID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.title, c.language, c.created_at, c.updated_at,
		       (SELECT max(m.created_at) FROM conversation_messages m WHERE m.conversation_id = c.id)
		FROM conversations c WHERE c.user_id = $1 ORDER BY c.updated_at DESC LIMIT $2 OFFSET $3`,
		p.UserID, pg.Limit(), pg.Offset())
	if err != nil {
		return nil, 0, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Conversation, error) {
		var c Conversation
		return c, r.Scan(&c.ID, &c.Title, &c.Language, &c.CreatedAt, &c.UpdatedAt, &c.LastAt)
	})
	return out, total, err
}

// loadConversation returns the conversation if p owns it (404 otherwise, so
// other users' conversation ids are not even confirmed to exist).
func (s *Service) loadConversation(ctx context.Context, db pgx.Tx, p auth.Principal, id uuid.UUID, lock bool) (*Conversation, *state, error) {
	q := `SELECT id, title, language, state, created_at, updated_at FROM conversations WHERE id = $1 AND user_id = $2`
	if lock {
		q += ` FOR UPDATE`
	}
	var (
		c   Conversation
		raw []byte
	)
	var row pgx.Row
	if db != nil {
		row = db.QueryRow(ctx, q, id, p.UserID)
	} else {
		row = s.pool.QueryRow(ctx, q, id, p.UserID)
	}
	if err := row.Scan(&c.ID, &c.Title, &c.Language, &raw, &c.CreatedAt, &c.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, apperr.NotFound("conversation")
		}
		return nil, nil, err
	}
	st := &state{Hour: -1}
	_ = json.Unmarshal(raw, st)
	return &c, st, nil
}

func (s *Service) GetConversation(ctx context.Context, p auth.Principal, id uuid.UUID) (*Conversation, error) {
	if err := s.requireCustomer(p); err != nil {
		return nil, err
	}
	c, _, err := s.loadConversation(ctx, nil, p, id, false)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, role, content, payload, engine, created_at FROM conversation_messages
		WHERE conversation_id = $1 AND role IN ('user', 'assistant') ORDER BY created_at, id LIMIT 500`, id)
	if err != nil {
		return nil, err
	}
	msgs, err := pgx.CollectRows(rows, scanMessage)
	if err != nil {
		return nil, err
	}
	// Refresh action statuses (they change when confirmed/cancelled/expired).
	statuses, err := s.actionStatuses(ctx, p.UserID, id)
	if err != nil {
		return nil, err
	}
	for i := range msgs {
		for j := range msgs[i].Actions {
			if st, ok := statuses[msgs[i].Actions[j].ID]; ok {
				msgs[i].Actions[j].Status = st
			}
		}
	}
	c.Messages = msgs
	return c, nil
}

func scanMessage(r pgx.CollectableRow) (Message, error) {
	var (
		m   Message
		raw []byte
	)
	if err := r.Scan(&m.ID, &m.Role, &m.Content, &raw, &m.Engine, &m.CreatedAt); err != nil {
		return m, err
	}
	var payload struct {
		Cards   []Card   `json:"cards"`
		Actions []Action `json:"actions"`
	}
	_ = json.Unmarshal(raw, &payload)
	m.Cards, m.Actions = payload.Cards, payload.Actions
	if m.Cards == nil {
		m.Cards = []Card{}
	}
	if m.Actions == nil {
		m.Actions = []Action{}
	}
	return m, nil
}

func (s *Service) actionStatuses(ctx context.Context, userID, convID uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, CASE WHEN status = 'pending' AND expires_at < now() THEN 'expired' ELSE status END
		FROM ai_pending_actions WHERE user_id = $1 AND conversation_id = $2`, userID, convID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var (
			id uuid.UUID
			st string
		)
		if err := rows.Scan(&id, &st); err != nil {
			return nil, err
		}
		out[id] = st
	}
	return out, rows.Err()
}

func (s *Service) DeleteConversation(ctx context.Context, p auth.Principal, id uuid.UUID) error {
	if err := s.requireCustomer(p); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM conversations WHERE id = $1 AND user_id = $2`, id, p.UserID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound("conversation")
	}
	return nil
}

// ---------- sending a message ----------

// Emit streams an event to the client ("meta", "tool", "token", "card", "action", "done", "error").
type Emit func(event string, data any)

// Reply is the final result of one turn.
type Reply struct {
	Message Message  `json:"message"`
	Cards   []Card   `json:"cards"`
	Actions []Action `json:"actions"`
}

// turn collects what tools produced during one reply.
type turn struct {
	s       *Service
	p       auth.Principal
	convID  uuid.UUID
	lang    string
	st      *state
	cards   []Card
	actions []Action
	emit    Emit
}

func (t *turn) card(c Card) {
	t.cards = append(t.cards, c)
	t.emit("card", c)
}

func (t *turn) action(a Action) {
	t.actions = append(t.actions, a)
	t.emit("action", a)
}

// Send processes one user message and streams the reply.
func (s *Service) Send(ctx context.Context, p auth.Principal, convID uuid.UUID, content string, emit Emit) (*Reply, error) {
	if err := s.requireCustomer(p); err != nil {
		return nil, err
	}
	content = strings.TrimSpace(content)
	v := validate.New()
	v.Len("content", content, 1, 2000)
	if err := v.Err(); err != nil {
		return nil, err
	}
	if emit == nil {
		emit = func(string, any) {}
	}
	conv, st, err := s.loadConversation(ctx, nil, p, convID, false)
	if err != nil {
		return nil, err
	}
	lang := nlp.DetectLanguage(content)
	if _, err := s.pool.Exec(ctx, `INSERT INTO conversation_messages (conversation_id, role, content) VALUES ($1, 'user', $2)`, convID, content); err != nil {
		return nil, err
	}
	if conv.Title == "New conversation" {
		_, _ = s.pool.Exec(ctx, `UPDATE conversations SET title = $2, language = $3 WHERE id = $1`, convID, nlp.Truncate(content, 60), lang)
	}

	t := &turn{s: s, p: p, convID: convID, lang: lang, st: st, emit: emit}
	engine := "baseline"
	var text string
	if s.ai.Enabled(ctx, "assistant") {
		emit("meta", map[string]any{"conversation_id": convID, "engine": "llm", "language": lang})
		text, err = s.runLLM(ctx, t, content)
		if err == nil {
			engine = "llm"
		} else {
			// Cards and pending actions already produced by tools stay valid: they hold real data.
			s.log.WarnContext(ctx, "assistant: llm failed, using baseline", "err", err)
			emit("meta", map[string]any{"conversation_id": convID, "engine": "baseline", "language": lang, "fallback": true})
		}
	} else {
		emit("meta", map[string]any{"conversation_id": convID, "engine": "baseline", "language": lang})
	}
	if engine == "baseline" {
		s.ai.LogBaseline(ctx, &p.UserID, "assistant", "rules")
		text = s.runBaseline(ctx, t, content)
		streamText(emit, text)
	}

	if t.cards == nil {
		t.cards = []Card{}
	}
	if t.actions == nil {
		t.actions = []Action{}
	}
	payload, _ := json.Marshal(map[string]any{"cards": t.cards, "actions": t.actions})
	stRaw, _ := json.Marshal(t.st)
	msg := Message{Role: "assistant", Content: text, Cards: t.cards, Actions: t.actions, Engine: engine}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO conversation_messages (conversation_id, role, content, payload, engine)
			VALUES ($1, 'assistant', $2, $3, $4) RETURNING id, created_at`, convID, text, payload, engine).Scan(&msg.ID, &msg.CreatedAt); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE conversations SET state = $2, updated_at = now() WHERE id = $1`, convID, stRaw)
		return err
	})
	if err != nil {
		return nil, err
	}
	emit("done", map[string]any{"message_id": msg.ID, "engine": engine})
	return &Reply{Message: msg, Cards: t.cards, Actions: t.actions}, nil
}

// streamText sends baseline replies in word-sized pieces so both engines feel the same in the UI.
func streamText(emit Emit, text string) {
	words := strings.SplitAfter(text, " ")
	var b strings.Builder
	for i, w := range words {
		b.WriteString(w)
		if b.Len() > 40 || i == len(words)-1 {
			emit("token", map[string]any{"text": b.String()})
			b.Reset()
		}
	}
}

// history returns recent user/assistant turns for the model (no tool payloads, no PII beyond what the user typed).
func (s *Service) history(ctx context.Context, convID uuid.UUID, limit int) ([]llm.Message, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT role, content FROM (
			SELECT role, content, created_at, id FROM conversation_messages
			WHERE conversation_id = $1 AND role IN ('user', 'assistant') AND content <> ''
			ORDER BY created_at DESC, id DESC LIMIT $2) t
		ORDER BY created_at, id`, convID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []llm.Message
	for rows.Next() {
		var role, content string
		if err := rows.Scan(&role, &content); err != nil {
			return nil, err
		}
		out = append(out, llm.Message{Role: llm.Role(role), Content: nlp.Truncate(content, 1500)})
	}
	return out, rows.Err()
}

// ---------- pending actions ----------

func (s *Service) createAction(ctx context.Context, t *turn, kind, summary string, params map[string]any) (*Action, error) {
	raw, _ := json.Marshal(params)
	a := Action{Kind: kind, Summary: summary, Params: params, Status: "pending"}
	// A newer proposal of the same kind replaces older unconfirmed ones in this conversation.
	if _, err := s.pool.Exec(ctx, `UPDATE ai_pending_actions SET status = 'cancelled', decided_at = now()
		WHERE user_id = $1 AND conversation_id = $2 AND action = $3 AND status = 'pending'`, t.p.UserID, t.convID, kind); err != nil {
		return nil, err
	}
	err := s.pool.QueryRow(ctx, `INSERT INTO ai_pending_actions (user_id, conversation_id, action, args, summary, expires_at)
		VALUES ($1, $2, $3, $4, $5, now() + $6::interval) RETURNING id, expires_at`,
		t.p.UserID, t.convID, kind, raw, summary, fmt.Sprintf("%d seconds", int(ActionTTL.Seconds()))).Scan(&a.ID, &a.ExpiresAt)
	if err != nil {
		return nil, err
	}
	t.action(a)
	return &a, nil
}

// ActionResult is returned by Confirm.
type ActionResult struct {
	Status string           `json:"status"` // executed
	Kind   string           `json:"kind"`
	Result *booking.Booking `json:"result"`
}

// Confirm executes a pending action after the human pressed Confirm. The
// action is claimed atomically (so a double click cannot book twice) and the
// booking service re-validates availability, ownership and state.
func (s *Service) Confirm(ctx context.Context, p auth.Principal, id uuid.UUID) (*ActionResult, error) {
	if err := s.requireCustomer(p); err != nil {
		return nil, err
	}
	var (
		kind   string
		raw    []byte
		convID *uuid.UUID
	)
	err := s.pool.QueryRow(ctx, `
		UPDATE ai_pending_actions SET status = 'confirmed', decided_at = now()
		WHERE id = $1 AND user_id = $2 AND status = 'pending' AND expires_at > now()
		RETURNING action, args, conversation_id`, id, p.UserID).Scan(&kind, &raw, &convID)
	if errors.Is(err, pgx.ErrNoRows) {
		var status string
		var expires time.Time
		e2 := s.pool.QueryRow(ctx, `SELECT status, expires_at FROM ai_pending_actions WHERE id = $1 AND user_id = $2`, id, p.UserID).Scan(&status, &expires)
		switch {
		case errors.Is(e2, pgx.ErrNoRows):
			return nil, apperr.NotFound("action")
		case e2 != nil:
			return nil, e2
		case status == "pending":
			_, _ = s.pool.Exec(ctx, `UPDATE ai_pending_actions SET status = 'expired' WHERE id = $1`, id)
			return nil, apperr.Conflict("action_expired", "This confirmation expired. Ask the assistant again to get a fresh one.")
		default:
			return nil, apperr.Conflict("action_already_"+status, "This action was already "+status+".")
		}
	}
	if err != nil {
		return nil, err
	}
	var args map[string]any
	_ = json.Unmarshal(raw, &args)

	var b *booking.Booking
	switch kind {
	case "create_booking":
		sid, _ := uuid.Parse(fmt.Sprint(args["service_id"]))
		start, perr := time.Parse(time.RFC3339, fmt.Sprint(args["starts_at"]))
		if perr != nil || sid == uuid.Nil {
			err = apperr.Invalid("invalid_action", "The stored action is invalid.")
			break
		}
		b, err = s.d.Bookings.Create(ctx, p, booking.CreateInput{ServiceID: sid, StartsAt: start,
			CustomerNotes: str(args["customer_notes"]), Address: str(args["address"]), Source: "assistant"})
	case "cancel_booking":
		bid, _ := uuid.Parse(fmt.Sprint(args["booking_id"]))
		b, err = s.d.Bookings.Cancel(ctx, p, bid, str(args["reason"]))
	default:
		err = apperr.Invalid("invalid_action", "Unknown action.")
	}
	if err != nil {
		res, _ := json.Marshal(map[string]any{"error": publicError(err)})
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE ai_pending_actions SET status = 'failed', result = $2 WHERE id = $1`, id, res)
		_ = audit.Write(ctx, s.pool, audit.Entry{ActorID: p.UserID, ActorRole: string(p.Role), Action: "assistant.action_failed",
			EntityType: "ai_pending_action", EntityID: id.String(), Metadata: map[string]any{"kind": kind, "error": publicError(err)}})
		if convID != nil {
			s.note(ctx, *convID, failureNote(kind, err))
		}
		return nil, err
	}
	res, _ := json.Marshal(map[string]any{"booking_id": b.ID, "reference": b.Reference, "status": b.Status})
	_, _ = s.pool.Exec(ctx, `UPDATE ai_pending_actions SET result = $2 WHERE id = $1`, id, res)
	_ = audit.Write(ctx, s.pool, audit.Entry{ActorID: p.UserID, ActorRole: string(p.Role), Action: "assistant.action_confirmed",
		EntityType: "booking", EntityID: b.ID.String(), Metadata: map[string]any{"kind": kind, "action_id": id.String(), "reference": b.Reference}})
	if convID != nil {
		s.note(ctx, *convID, successNote(kind, b))
	}
	return &ActionResult{Status: "executed", Kind: kind, Result: b}, nil
}

// CancelAction discards a pending action.
func (s *Service) CancelAction(ctx context.Context, p auth.Principal, id uuid.UUID) error {
	if err := s.requireCustomer(p); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE ai_pending_actions SET status = 'cancelled', decided_at = now()
		WHERE id = $1 AND user_id = $2 AND status = 'pending'`, id, p.UserID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		_ = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ai_pending_actions WHERE id = $1 AND user_id = $2)`, id, p.UserID).Scan(&exists)
		if !exists {
			return apperr.NotFound("action")
		}
		return apperr.Conflict("action_not_pending", "This action is no longer waiting for confirmation.")
	}
	return nil
}

// note appends an assistant message recording the outcome of a confirmation.
func (s *Service) note(ctx context.Context, convID uuid.UUID, text string) {
	_, err := s.pool.Exec(context.WithoutCancel(ctx), `INSERT INTO conversation_messages (conversation_id, role, content, engine) VALUES ($1, 'assistant', $2, 'system')`, convID, text)
	if err != nil {
		s.log.Warn("assistant: note", "err", err)
	}
}

func successNote(kind string, b *booking.Booking) string {
	if kind == "cancel_booking" {
		return fmt.Sprintf("Booking %s was cancelled. Any refund due is shown on the booking page.", b.Reference)
	}
	return fmt.Sprintf("Booking %s was requested for %s. The provider will accept or decline it within 24 hours; you pay after acceptance.",
		b.Reference, localTime(b.StartsAt, b.Timezone))
}

func failureNote(kind string, err error) string {
	what := "make the booking"
	if kind == "cancel_booking" {
		what = "cancel the booking"
	}
	return "I could not " + what + ": " + publicError(err)
}

func publicError(err error) string {
	if e, ok := apperr.As(err); ok {
		return e.PublicMessage()
	}
	return "Something went wrong."
}

func str(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}
