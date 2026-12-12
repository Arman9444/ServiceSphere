// Package notification delivers in-app notifications (stored + streamed live
// over Server-Sent Events) and email. It reacts to domain events from the
// outbox; nothing else in the system calls it directly.
package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/events"
	"github.com/Arman9444/ServiceSphere/internal/jobs"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/platform/mailer"
	"github.com/Arman9444/ServiceSphere/internal/platform/pubsub"
)

type Notification struct {
	ID        uuid.UUID      `json:"id"`
	Type      string         `json:"type"`
	Title     string         `json:"title"`
	Body      string         `json:"body"`
	Data      map[string]any `json:"data"`
	ReadAt    *time.Time     `json:"read_at"`
	CreatedAt time.Time      `json:"created_at"`
}

type Service struct {
	pool      *pgxpool.Pool
	broker    pubsub.Broker
	mail      mailer.Mailer
	log       *slog.Logger
	publicURL string
}

func NewService(pool *pgxpool.Pool, broker pubsub.Broker, mail mailer.Mailer, log *slog.Logger, publicURL string) *Service {
	return &Service{pool: pool, broker: broker, mail: mail, log: log, publicURL: publicURL}
}

func channel(userID uuid.UUID) string { return "notif:" + userID.String() }

// Notify stores a notification (idempotently via dedupeKey), pushes it to live
// streams and optionally queues an email.
func (s *Service) Notify(ctx context.Context, userID uuid.UUID, typ, title, body string, data map[string]any, dedupeKey string, email bool) error {
	if data == nil {
		data = map[string]any{}
	}
	raw, _ := json.Marshal(data)
	var n Notification
	err := s.pool.QueryRow(ctx, `INSERT INTO notifications (user_id, type, title, body, data, dedupe_key)
		VALUES ($1, $2, $3, $4, $5, nullif($6, '')) ON CONFLICT (user_id, dedupe_key) DO NOTHING
		RETURNING id, created_at`, userID, typ, title, body, raw, dedupeKey).Scan(&n.ID, &n.CreatedAt)
	if database.IsNoRows(err) {
		return nil // already delivered by an earlier attempt
	}
	if err != nil {
		return err
	}
	n.Type, n.Title, n.Body, n.Data = typ, title, body, data
	if msg, err := json.Marshal(n); err == nil {
		_ = s.broker.Publish(ctx, channel(userID), msg)
	}
	if email {
		var to, name string
		var status string
		if err := s.pool.QueryRow(ctx, `SELECT email, full_name, status FROM users WHERE id = $1`, userID).Scan(&to, &name, &status); err == nil && status == "active" {
			link := s.publicURL
			if l, ok := data["link"].(string); ok {
				link = s.publicURL + l
			}
			return jobs.Enqueue(ctx, s.pool, mailer.JobKind, mailer.EmailJob{To: to, Template: "notification",
				Data: map[string]string{"name": name, "title": title, "body": body, "link": link}},
				jobs.Options{DedupeKey: "email:" + dedupeKey + ":" + userID.String()})
		}
	}
	return nil
}

func (s *Service) List(ctx context.Context, userID uuid.UUID, unreadOnly bool, pg httpx.Pagination) ([]Notification, int64, int64, error) {
	var total, unread int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE NOT $2 OR read_at IS NULL), count(*) FILTER (WHERE read_at IS NULL)
		FROM notifications WHERE user_id = $1`, userID, unreadOnly).Scan(&total, &unread); err != nil {
		return nil, 0, 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id, type, title, body, data, read_at, created_at FROM notifications
		WHERE user_id = $1 AND (NOT $2 OR read_at IS NULL) ORDER BY created_at DESC, id LIMIT $3 OFFSET $4`,
		userID, unreadOnly, pg.Limit(), pg.Offset())
	if err != nil {
		return nil, 0, 0, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Notification, error) {
		var n Notification
		err := r.Scan(&n.ID, &n.Type, &n.Title, &n.Body, &n.Data, &n.ReadAt, &n.CreatedAt)
		return n, err
	})
	return list, total, unread, err
}

func (s *Service) MarkRead(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `UPDATE notifications SET read_at = coalesce(read_at, now()) WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound("notification")
	}
	return nil
}

func (s *Service) MarkAllRead(ctx context.Context, userID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE notifications SET read_at = now() WHERE user_id = $1 AND read_at IS NULL`, userID)
	return err
}

// ---------- jobs ----------

// SendEmailJob renders, records and sends an email (job kind mailer.JobKind).
func (s *Service) SendEmailJob(ctx context.Context, job jobs.Job) error {
	var ej mailer.EmailJob
	if err := job.Decode(&ej); err != nil {
		return jobs.Permanent(err)
	}
	msg, err := mailer.Render(ej)
	if err != nil {
		return jobs.Permanent(err)
	}
	dedupe := fmt.Sprintf("job:%d", job.ID)
	var id uuid.UUID
	err = s.pool.QueryRow(ctx, `INSERT INTO email_messages (to_email, subject, body_text, template, dedupe_key)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (dedupe_key) DO UPDATE SET status = email_messages.status RETURNING id`,
		msg.To, msg.Subject, msg.Body, ej.Template, dedupe).Scan(&id)
	if err != nil {
		return err
	}
	if err := s.mail.Send(ctx, msg); err != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE email_messages SET status = 'failed', error = $2 WHERE id = $1`, id, err.Error())
		return err // retried with backoff
	}
	_, err = s.pool.Exec(ctx, `UPDATE email_messages SET status = 'sent', sent_at = now(), error = NULL WHERE id = $1`, id)
	return err
}

// FromEventJob turns domain events into notifications for the right people.
func (s *Service) FromEventJob(ctx context.Context, job jobs.Job) error {
	var env events.Envelope
	if err := job.Decode(&env); err != nil {
		return jobs.Permanent(err)
	}
	var p map[string]any
	_ = json.Unmarshal(env.Payload, &p)
	key := fmt.Sprintf("evt:%d", env.EventID)
	uid := func(k string) uuid.UUID {
		v, _ := p[k].(string)
		id, _ := uuid.Parse(v)
		return id
	}
	str := func(k string) string { v, _ := p[k].(string); return v }

	switch env.Type {
	case events.BookingCreated:
		ref, title := s.bookingLabel(ctx, env.AggregateID)
		var who string
		var at time.Time
		if err := s.pool.QueryRow(ctx, `SELECT u.full_name, b.starts_at AT TIME ZONE pp.timezone FROM bookings b
			JOIN users u ON u.id = b.customer_id JOIN provider_profiles pp ON pp.id = b.provider_id WHERE b.id = $1`,
			env.AggregateID).Scan(&who, &at); err != nil {
			return fmt.Errorf("load booking for notification: %w", err) // retried by the job queue
		}
		return s.Notify(ctx, uid("provider_user_id"), "booking.requested", "New booking request",
			fmt.Sprintf("%s requested %s for %s (%s). Accept or decline it soon — unanswered requests expire after 24 hours.",
				who, title, at.Format("Mon 2 Jan, 15:04"), ref),
			map[string]any{"booking_id": env.AggregateID, "link": "/provider/bookings/" + env.AggregateID}, key, true)

	case events.BookingStatusChanged:
		ref, title := s.bookingLabel(ctx, env.AggregateID)
		to, actor := str("to"), str("actor_role")
		link := "/bookings/" + env.AggregateID
		msgs := map[string][2]string{
			"accepted":    {"Booking accepted", "%s for %s was accepted. Complete payment to confirm your slot."},
			"rejected":    {"Booking declined", "%s for %s was declined by the provider. Your slot has been released."},
			"confirmed":   {"Booking confirmed", "Payment received — %s for %s is confirmed."},
			"in_progress": {"Your service has started", "The provider started %s (%s)."},
			"completed":   {"Service completed", "%s for %s is complete. How did it go? Leave a review."},
			"expired":     {"Booking expired", "%s for %s expired because it wasn't actioned in time."},
			"cancelled":   {"Booking cancelled", "%s for %s was cancelled."},
		}
		if m, ok := msgs[to]; ok && actor != "customer" {
			if err := s.Notify(ctx, uid("customer_id"), "booking."+to, m[0], fmt.Sprintf(m[1], ref, title),
				map[string]any{"booking_id": env.AggregateID, "link": link}, key, to != "in_progress"); err != nil {
				return err
			}
		}
		if actor == "customer" && (to == "cancelled" || to == "disputed") {
			verb := map[string]string{"cancelled": "cancelled", "disputed": "opened a dispute on"}[to]
			return s.Notify(ctx, uid("provider_user_id"), "booking."+to, "Booking "+to,
				fmt.Sprintf("The customer %s %s (%s).", verb, ref, title),
				map[string]any{"booking_id": env.AggregateID, "link": "/provider/bookings/" + env.AggregateID}, key+":p", true)
		}
		if to == "confirmed" {
			return s.Notify(ctx, uid("provider_user_id"), "booking.confirmed", "Booking paid & confirmed",
				fmt.Sprintf("%s for %s is paid and confirmed.", ref, title),
				map[string]any{"booking_id": env.AggregateID, "link": "/provider/bookings/" + env.AggregateID}, key+":p", false)
		}
		return nil

	case events.BookingRescheduled:
		ref, title := s.bookingLabel(ctx, env.AggregateID)
		return s.Notify(ctx, uid("provider_user_id"), "booking.rescheduled", "Booking rescheduled",
			fmt.Sprintf("The customer moved %s (%s) to a new time.", ref, title),
			map[string]any{"booking_id": env.AggregateID, "link": "/provider/bookings/" + env.AggregateID}, key, true)

	case events.RefundUpdated:
		if str("status") != "succeeded" && str("status") != "rejected" {
			return nil
		}
		title := map[string]string{"succeeded": "Refund processed", "rejected": "Refund request declined"}[str("status")]
		return s.Notify(ctx, uid("customer_id"), "refund."+str("status"), title,
			fmt.Sprintf("Refund of ৳%.2f: %s.", toTaka(p["amount_cents"]), str("status")),
			map[string]any{"booking_id": str("booking_id"), "link": "/bookings/" + str("booking_id")}, key, true)

	case events.ProviderVerification:
		status := str("status")
		body := "Your business is verified. Publish services to start receiving bookings."
		if status == "rejected" {
			body = "Verification was not approved: " + str("note") + ". You can upload new documents."
		}
		return s.Notify(ctx, uid("user_id"), "provider.verification_"+status, "Verification "+status, body,
			map[string]any{"link": "/provider/verification"}, key, true)

	case events.ReviewCreated:
		return s.Notify(ctx, uid("provider_user_id"), "review.created", "New review",
			fmt.Sprintf("You received a %v-star review.", p["rating"]),
			map[string]any{"review_id": env.AggregateID, "link": "/provider/reviews"}, key, false)

	case events.TicketCreated:
		return s.Notify(ctx, uid("requester_id"), "support.ticket_created", "We received your request",
			fmt.Sprintf("Ticket %s is open. Our team will reply here.", str("reference")),
			map[string]any{"ticket_id": env.AggregateID, "link": "/support/" + env.AggregateID}, key, false)
	}
	return nil
}

func toTaka(v any) float64 {
	f, _ := v.(float64)
	return f / 100
}

func (s *Service) bookingLabel(ctx context.Context, id string) (ref, title string) {
	_ = s.pool.QueryRow(ctx, `SELECT reference, service_title FROM bookings WHERE id = $1`, id).Scan(&ref, &title)
	return ref, title
}

// ---------- HTTP ----------

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// Routes: /me/notifications
func (h *Handler) Routes(r chi.Router) {
	r.Get("/", h.list)
	r.Get("/stream", h.stream)
	r.Post("/{id}/read", h.read)
	r.Post("/read-all", h.readAll)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	pg := httpx.ParsePagination(r, 20)
	list, total, unread, err := h.svc.List(r.Context(), p.UserID, httpx.QueryString(r, "unread") == "true", pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": list, "meta": map[string]any{
		"page": pg.Page, "page_size": pg.PageSize, "total": total, "unread": unread}})
}

func (h *Handler) read(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.MarkRead(r.Context(), p.UserID, id); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) readAll(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	if err := h.svc.MarkAllRead(r.Context(), p.UserID); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

// stream is a Server-Sent Events endpoint. SSE is one-directional (server →
// browser), works over plain HTTP and reconnects automatically — simpler than
// WebSockets for notifications.
func (h *Handler) stream(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	flusher, ok := w.(http.Flusher)
	if !ok {
		httpx.Error(w, r, apperr.Unavailable("streaming_unsupported", "Streaming is not supported."))
		return
	}
	// Long-lived response: lift the server-wide write timeout for this request.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	msgs, stop := h.svc.broker.Subscribe(r.Context(), channel(p.UserID))
	defer stop()
	fmt.Fprint(w, "retry: 5000\n\n")
	flusher.Flush()
	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case msg, ok := <-msgs:
			if !ok {
				return
			}
			fmt.Fprintf(w, "event: notification\ndata: %s\n\n", msg)
			flusher.Flush()
		}
	}
}
