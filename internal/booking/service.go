// Package booking implements the booking lifecycle: slot computation,
// creation with double-booking prevention, the status state machine,
// cancellation with refunds, rescheduling and expiry.
package booking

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

	"github.com/Arman9444/ServiceSphere/internal/audit"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/events"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
)

type Booking struct {
	ID                 uuid.UUID  `json:"id"`
	Reference          string     `json:"reference"`
	CustomerID         uuid.UUID  `json:"customer_id"`
	CustomerName       string     `json:"customer_name"`
	CustomerPhone      *string    `json:"customer_phone,omitempty"`
	ProviderID         uuid.UUID  `json:"provider_id"`
	ProviderUserID     uuid.UUID  `json:"-"`
	ProviderName       string     `json:"provider_name"`
	ServiceID          uuid.UUID  `json:"service_id"`
	ServiceTitle       string     `json:"service_title"`
	CategoryName       string     `json:"category_name"`
	StartsAt           time.Time  `json:"starts_at"`
	EndsAt             time.Time  `json:"ends_at"`
	Timezone           string     `json:"timezone"`
	Status             Status     `json:"status"`
	PriceCents         int64      `json:"price_cents"`
	PlatformFeeCents   int64      `json:"platform_fee_cents"`
	Currency           string     `json:"currency"`
	CustomerNotes      string     `json:"customer_notes"`
	Address            string     `json:"address,omitempty"`
	Source             string     `json:"source"`
	CancellationReason *string    `json:"cancellation_reason,omitempty"`
	PaymentStatus      *string    `json:"payment_status"`
	HasReview          bool       `json:"has_review"`
	AllowedActions     []Status   `json:"allowed_actions"`
	AcceptedAt         *time.Time `json:"accepted_at,omitempty"`
	ConfirmedAt        *time.Time `json:"confirmed_at,omitempty"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
	CancelledAt        *time.Time `json:"cancelled_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
}

const bookingSelect = `
	SELECT b.id, b.reference, b.customer_id, cu.full_name, cu.phone, b.provider_id, pp.user_id, pp.business_name,
	       b.service_id, b.service_title, c.name, b.starts_at, b.ends_at, pp.timezone, b.status, b.price_cents,
	       b.platform_fee_cents, b.currency, b.customer_notes, b.address, b.source, b.cancellation_reason,
	       (SELECT p.status FROM payments p WHERE p.booking_id = b.id ORDER BY p.created_at DESC LIMIT 1),
	       EXISTS (SELECT 1 FROM reviews r WHERE r.booking_id = b.id),
	       b.accepted_at, b.confirmed_at, b.completed_at, b.cancelled_at, b.created_at
	FROM bookings b
	JOIN users cu ON cu.id = b.customer_id
	JOIN provider_profiles pp ON pp.id = b.provider_id
	JOIN services s ON s.id = b.service_id
	JOIN service_categories c ON c.id = s.category_id `

func scanBooking(row pgx.Row) (*Booking, error) {
	var b Booking
	err := row.Scan(&b.ID, &b.Reference, &b.CustomerID, &b.CustomerName, &b.CustomerPhone, &b.ProviderID, &b.ProviderUserID, &b.ProviderName,
		&b.ServiceID, &b.ServiceTitle, &b.CategoryName, &b.StartsAt, &b.EndsAt, &b.Timezone, &b.Status, &b.PriceCents,
		&b.PlatformFeeCents, &b.Currency, &b.CustomerNotes, &b.Address, &b.Source, &b.CancellationReason,
		&b.PaymentStatus, &b.HasReview, &b.AcceptedAt, &b.ConfirmedAt, &b.CompletedAt, &b.CancelledAt, &b.CreatedAt)
	if database.IsNoRows(err) {
		return nil, apperr.NotFound("booking")
	}
	return &b, err
}

// Refunder is implemented by the payment module. Booking cancellation calls it
// inside the cancellation transaction so the booking and its refund change together.
type Refunder interface {
	RefundForBooking(ctx context.Context, tx pgx.Tx, bookingID uuid.UUID, percent int, policy, reason string, actor auth.Principal) error
}

type Service struct {
	pool     *pgxpool.Pool
	log      *slog.Logger
	feeBps   int
	refunder Refunder
	now      func() time.Time
}

func NewService(pool *pgxpool.Pool, log *slog.Logger, feeBps int) *Service {
	return &Service{pool: pool, log: log, feeBps: feeBps, now: time.Now}
}

// SetRefunder injects the payment module (avoids an import cycle).
func (s *Service) SetRefunder(r Refunder) { s.refunder = r }

// SetClock is used by tests.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

func actorOf(p auth.Principal) Actor {
	switch {
	case p.IsSystem():
		return ActorSystem
	case p.IsAdmin():
		return ActorAdmin
	case p.IsProvider():
		return ActorProvider
	default:
		return ActorCustomer
	}
}

// ---------- availability ----------

type serviceInfo struct {
	ProviderID     uuid.UUID
	ProviderUserID uuid.UUID
	Title          string
	PriceCents     int64
	Currency       string
	Duration       time.Duration
	Bookable       bool
}

func loadServiceInfo(ctx context.Context, db database.DBTX, serviceID uuid.UUID) (*serviceInfo, error) {
	var si serviceInfo
	var minutes int
	err := db.QueryRow(ctx, `
		SELECT s.provider_id, p.user_id, s.title, s.price_cents, s.currency, s.duration_minutes,
		       s.status = 'active' AND s.deleted_at IS NULL AND p.verification_status = 'approved' AND u.status = 'active'
		FROM services s JOIN provider_profiles p ON p.id = s.provider_id JOIN users u ON u.id = p.user_id
		WHERE s.id = $1`, serviceID).Scan(&si.ProviderID, &si.ProviderUserID, &si.Title, &si.PriceCents, &si.Currency, &minutes, &si.Bookable)
	if database.IsNoRows(err) {
		return nil, apperr.NotFound("service")
	}
	si.Duration = time.Duration(minutes) * time.Minute
	return &si, err
}

// LoadSchedule builds the scheduling input for a provider around one local date.
// excludeBooking lets rescheduling ignore the booking being moved.
func LoadSchedule(ctx context.Context, db database.DBTX, providerID uuid.UUID, date time.Time, excludeBooking uuid.UUID) (*Schedule, error) {
	var tz string
	var notice, horizon, interval int
	if err := db.QueryRow(ctx, `SELECT timezone, min_notice_minutes, booking_horizon_days, slot_interval_minutes
		FROM provider_profiles WHERE id = $1`, providerID).Scan(&tz, &notice, &horizon, &interval); err != nil {
		if database.IsNoRows(err) {
			return nil, apperr.NotFound("provider")
		}
		return nil, err
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	s := &Schedule{
		Location: loc, Weekly: map[time.Weekday][]ClockSpan{}, Overrides: map[string]DayOverride{},
		Interval: time.Duration(interval) * time.Minute, MinNotice: time.Duration(notice) * time.Minute, HorizonDays: horizon,
	}
	rows, err := db.Query(ctx, `SELECT weekday, extract(epoch from start_time)::bigint, extract(epoch from end_time)::bigint
		FROM provider_availability WHERE provider_id = $1`, providerID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var wd int
		var st, en int64
		if err := rows.Scan(&wd, &st, &en); err != nil {
			rows.Close()
			return nil, err
		}
		s.Weekly[time.Weekday(wd)] = append(s.Weekly[time.Weekday(wd)], ClockSpan{time.Duration(st) * time.Second, time.Duration(en) * time.Second})
	}
	rows.Close()

	local := date.In(loc)
	day := DayWindowUTC(loc, local.Year(), local.Month(), local.Day())
	rows, err = db.Query(ctx, `SELECT to_char(date, 'YYYY-MM-DD'), kind, coalesce(extract(epoch from start_time)::bigint, 0), coalesce(extract(epoch from end_time)::bigint, 0)
		FROM availability_exceptions WHERE provider_id = $1 AND date BETWEEN $2::date - 1 AND $2::date + 1`, providerID, local.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var d, kind string
		var st, en int64
		if err := rows.Scan(&d, &kind, &st, &en); err != nil {
			rows.Close()
			return nil, err
		}
		s.Overrides[d] = DayOverride{Unavailable: kind == "unavailable", Hours: ClockSpan{time.Duration(st) * time.Second, time.Duration(en) * time.Second}}
	}
	rows.Close()

	rows, err = db.Query(ctx, `SELECT starts_at, ends_at FROM bookings
		WHERE provider_id = $1 AND status IN ('pending','accepted','confirmed','in_progress')
		  AND starts_at < $3 AND ends_at > $2 AND id <> $4`, providerID, day.Start.Add(-24*time.Hour), day.End.Add(24*time.Hour), excludeBooking)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var w Window
		if err := rows.Scan(&w.Start, &w.End); err != nil {
			rows.Close()
			return nil, err
		}
		s.Busy = append(s.Busy, w)
	}
	rows.Close()
	return s, rows.Err()
}

type DaySlots struct {
	Date     string `json:"date"`
	Timezone string `json:"timezone"`
	Slots    []Slot `json:"slots"`
}

// AvailableSlots is the public, deterministic availability query (also used by AI tools).
func (s *Service) AvailableSlots(ctx context.Context, serviceID uuid.UUID, date string) (*DaySlots, error) {
	si, err := loadServiceInfo(ctx, s.pool, serviceID)
	if err != nil {
		return nil, err
	}
	if !si.Bookable {
		return nil, apperr.NotFound("service")
	}
	return s.slotsFor(ctx, s.pool, si, date)
}

func (s *Service) slotsFor(ctx context.Context, db database.DBTX, si *serviceInfo, date string) (*DaySlots, error) {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return nil, apperr.Validation(map[string]string{"date": "must be YYYY-MM-DD"})
	}
	// Interpret the date at noon UTC to pick the right local day for any timezone offset.
	sched, err := LoadSchedule(ctx, db, si.ProviderID, d.Add(12*time.Hour), uuid.Nil)
	if err != nil {
		return nil, err
	}
	slots := sched.Slots(d.Year(), d.Month(), d.Day(), si.Duration, s.now())
	if slots == nil {
		slots = []Slot{}
	}
	return &DaySlots{Date: date, Timezone: sched.Location.String(), Slots: slots}, nil
}

// NextAvailable scans forward up to `days` days and returns dates that have slots.
func (s *Service) NextAvailable(ctx context.Context, serviceID uuid.UUID, from time.Time, days int) ([]DaySlots, error) {
	si, err := loadServiceInfo(ctx, s.pool, serviceID)
	if err != nil {
		return nil, err
	}
	if !si.Bookable {
		return nil, apperr.NotFound("service")
	}
	var out []DaySlots
	for i := 0; i < days && len(out) < 5; i++ {
		ds, err := s.slotsFor(ctx, s.pool, si, from.AddDate(0, 0, i).Format("2006-01-02"))
		if err != nil {
			return nil, err
		}
		if len(ds.Slots) > 0 {
			out = append(out, *ds)
		}
	}
	return out, nil
}

// ---------- creation ----------

type CreateInput struct {
	ServiceID     uuid.UUID `json:"service_id"`
	StartsAt      time.Time `json:"starts_at"`
	CustomerNotes string    `json:"customer_notes"`
	Address       string    `json:"address"`
	Source        string    `json:"-"`
}

var errSlotTaken = apperr.Conflict("slot_unavailable", "That time slot is no longer available. Please pick another time.")

// Create books a slot. Concurrency strategy (see docs/learning-guide/05_SQL_TRANSACTIONS_AND_CONCURRENCY.md):
//  1. Lock the provider row (SELECT … FOR UPDATE): concurrent bookings for the
//     same provider queue up here, so availability is checked against a stable view.
//  2. Re-compute slots inside the transaction and verify the requested start.
//  3. INSERT. The exclusion constraint bookings_no_overlap is the final guard,
//     even against code paths that forget step 1.
func (s *Service) Create(ctx context.Context, p auth.Principal, in CreateInput) (*Booking, error) {
	if !p.IsCustomer() {
		return nil, apperr.Forbidden("Only customer accounts can book services.")
	}
	v := validate.New()
	v.Check(in.ServiceID != uuid.Nil, "service_id", "is required")
	v.Check(!in.StartsAt.IsZero(), "starts_at", "is required (RFC 3339)")
	v.MaxLen("customer_notes", in.CustomerNotes, 1000)
	v.MaxLen("address", in.Address, 300)
	if err := v.Err(); err != nil {
		return nil, err
	}
	if in.Source == "" {
		in.Source = "web"
	}
	var id uuid.UUID
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		si, err := loadServiceInfo(ctx, tx, in.ServiceID)
		if err != nil {
			return err
		}
		if !si.Bookable {
			return apperr.Conflict("service_unavailable", "This service is not currently accepting bookings.")
		}
		if si.ProviderUserID == p.UserID {
			return apperr.Forbidden("You cannot book your own service.")
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM provider_profiles WHERE id = $1 FOR UPDATE`, si.ProviderID); err != nil {
			return err
		}
		sched, err := LoadSchedule(ctx, tx, si.ProviderID, in.StartsAt, uuid.Nil)
		if err != nil {
			return err
		}
		if !sched.Bookable(in.StartsAt, si.Duration, s.now()) {
			return errSlotTaken
		}
		fee := si.PriceCents * int64(s.feeBps) / 10_000
		err = tx.QueryRow(ctx, `
			INSERT INTO bookings (reference, customer_id, provider_id, service_id, service_title, starts_at, ends_at, status,
			                      price_cents, platform_fee_cents, currency, customer_notes, address, source)
			VALUES ($1, $2, $3, $4, $5, $6, $7, 'pending', $8, $9, $10, $11, $12, $13) RETURNING id`,
			newReference("SS"), p.UserID, si.ProviderID, in.ServiceID, si.Title, in.StartsAt.UTC(), in.StartsAt.Add(si.Duration).UTC(),
			si.PriceCents, fee, si.Currency, strings.TrimSpace(in.CustomerNotes), strings.TrimSpace(in.Address), in.Source).Scan(&id)
		if database.IsExclusionViolation(err) {
			return errSlotTaken
		}
		if err != nil {
			return err
		}
		if err := insertHistory(ctx, tx, id, "", StatusPending, p, "booking requested"); err != nil {
			return err
		}
		if err := events.Publish(ctx, tx, events.Event{Type: events.BookingCreated, AggregateType: "booking", AggregateID: id.String(),
			Payload: map[string]any{"booking_id": id, "customer_id": p.UserID, "provider_user_id": si.ProviderUserID, "service_id": in.ServiceID}}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{ActorID: p.UserID, ActorRole: string(p.Role), Action: "booking.created", EntityType: "booking", EntityID: id.String()})
	})
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, p, id)
}

func insertHistory(ctx context.Context, db database.DBTX, bookingID uuid.UUID, from, to Status, p auth.Principal, reason string) error {
	var actor *uuid.UUID
	if p.UserID != uuid.Nil {
		actor = &p.UserID
	}
	var fromPtr *string
	if from != "" {
		f := string(from)
		fromPtr = &f
	}
	_, err := db.Exec(ctx, `INSERT INTO booking_status_history (booking_id, from_status, to_status, actor_id, actor_role, reason)
		VALUES ($1, $2, $3, $4, $5, $6)`, bookingID, fromPtr, string(to), actor, string(actorOf(p)), reason)
	return err
}

const refAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no 0/O/1/I to avoid confusion

func newReference(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = refAlphabet[int(b[i])%len(refAlphabet)]
	}
	return prefix + "-" + string(b)
}

// ---------- reads ----------

// Get returns a booking if p is its customer, its provider, or an admin.
func (s *Service) Get(ctx context.Context, p auth.Principal, id uuid.UUID) (*Booking, error) {
	b, err := scanBooking(s.pool.QueryRow(ctx, bookingSelect+`WHERE b.id = $1`, id))
	if err != nil {
		return nil, err
	}
	if !canView(p, b) {
		return nil, apperr.NotFound("booking") // 404, not 403: do not reveal existence
	}
	s.decorate(p, b)
	return b, nil
}

func canView(p auth.Principal, b *Booking) bool {
	return p.IsAdmin() || p.IsSystem() || b.CustomerID == p.UserID || b.ProviderUserID == p.UserID
}

// decorate applies privacy rules and computes the actions the viewer may take.
func (s *Service) decorate(p auth.Principal, b *Booking) {
	actor := actorOf(p)
	switch actor {
	case ActorProvider:
		// Data minimisation: a provider sees the customer's phone and address only
		// once they have committed to the job.
		switch b.Status {
		case StatusAccepted, StatusConfirmed, StatusInProgress, StatusCompleted, StatusDisputed:
		default:
			b.CustomerPhone = nil
			b.Address = ""
		}
	case ActorCustomer:
		b.CustomerPhone = nil // their own number; no need to echo it
	}
	b.AllowedActions = AllowedNext(b.Status, actor)
	if b.AllowedActions == nil {
		b.AllowedActions = []Status{}
	}
}

type ListFilter struct {
	Status string
	From   *time.Time
	To     *time.Time
	Query  string
	Page   httpx.Pagination
}

// List returns bookings visible to p: own bookings for customers, received
// bookings for providers, everything for admins.
func (s *Service) List(ctx context.Context, p auth.Principal, f ListFilter) ([]Booking, int64, error) {
	// Admins see everything. $1 must still appear with a type: an unused
	// parameter makes PostgreSQL fail with "could not determine data type".
	scope := "$1::uuid IS NOT NULL"
	switch {
	case p.IsCustomer():
		scope = "b.customer_id = $1"
	case p.IsProvider():
		scope = "pp.user_id = $1"
	}
	where := `WHERE ` + scope + ` AND ($2 = '' OR b.status = ANY(string_to_array($2, ',')))
		AND ($3::timestamptz IS NULL OR b.starts_at >= $3) AND ($4::timestamptz IS NULL OR b.starts_at < $4)
		AND ($5 = '' OR b.reference ILIKE '%' || $5 || '%' OR b.service_title ILIKE '%' || $5 || '%' OR cu.full_name ILIKE '%' || $5 || '%')`
	args := []any{p.UserID, f.Status, f.From, f.To, f.Query}
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM bookings b JOIN users cu ON cu.id = b.customer_id
		JOIN provider_profiles pp ON pp.id = b.provider_id `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := "b.starts_at DESC"
	if f.From != nil {
		order = "b.starts_at ASC" // upcoming views read chronologically
	}
	rows, err := s.pool.Query(ctx, bookingSelect+where+` ORDER BY `+order+`, b.id LIMIT $6 OFFSET $7`,
		append(args, f.Page.Limit(), f.Page.Offset())...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Booking{}
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return nil, 0, err
		}
		s.decorate(p, b)
		out = append(out, *b)
	}
	return out, total, rows.Err()
}

type HistoryEntry struct {
	FromStatus *string   `json:"from_status"`
	ToStatus   string    `json:"to_status"`
	ActorRole  string    `json:"actor_role"`
	Reason     string    `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}

func (s *Service) History(ctx context.Context, p auth.Principal, id uuid.UUID) ([]HistoryEntry, error) {
	if _, err := s.Get(ctx, p, id); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT from_status, to_status, actor_role, reason, created_at
		FROM booking_status_history WHERE booking_id = $1 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (HistoryEntry, error) {
		var h HistoryEntry
		err := r.Scan(&h.FromStatus, &h.ToStatus, &h.ActorRole, &h.Reason, &h.CreatedAt)
		return h, err
	})
}

// ---------- transitions ----------

type lockedBooking struct {
	ID             uuid.UUID
	CustomerID     uuid.UUID
	ProviderID     uuid.UUID
	ProviderUserID uuid.UUID
	ServiceID      uuid.UUID
	Status         Status
	StartsAt       time.Time
	EndsAt         time.Time
	CompletedAt    *time.Time
}

func lockBooking(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*lockedBooking, error) {
	var b lockedBooking
	err := tx.QueryRow(ctx, `SELECT b.id, b.customer_id, b.provider_id, pp.user_id, b.service_id, b.status, b.starts_at, b.ends_at, b.completed_at
		FROM bookings b JOIN provider_profiles pp ON pp.id = b.provider_id WHERE b.id = $1 FOR UPDATE OF b`, id).
		Scan(&b.ID, &b.CustomerID, &b.ProviderID, &b.ProviderUserID, &b.ServiceID, &b.Status, &b.StartsAt, &b.EndsAt, &b.CompletedAt)
	if database.IsNoRows(err) {
		return nil, apperr.NotFound("booking")
	}
	return &b, err
}

func (b *lockedBooking) participant(p auth.Principal) bool {
	return p.IsAdmin() || p.IsSystem() || b.CustomerID == p.UserID || b.ProviderUserID == p.UserID
}

// Transition moves a booking along the state machine (accept, reject, start,
// complete). Cancellation and disputes have dedicated methods because they
// carry extra business rules (refunds, evidence).
func (s *Service) Transition(ctx context.Context, p auth.Principal, id uuid.UUID, to Status, reason string) (*Booking, error) {
	switch to {
	case StatusCancelled:
		return s.Cancel(ctx, p, id, reason)
	case StatusDisputed:
		return nil, apperr.Invalid("use_dispute_endpoint", "Open a dispute with POST /api/v1/bookings/{id}/dispute.")
	case StatusConfirmed:
		return nil, apperr.Forbidden("Bookings are confirmed automatically when payment succeeds.")
	}
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		b, err := lockBooking(ctx, tx, id)
		if err != nil {
			return err
		}
		if !b.participant(p) {
			return apperr.NotFound("booking")
		}
		// A provider acting on someone else's booking is filtered above; a customer cannot act as provider.
		actor := actorOf(p)
		if actor == ActorProvider && b.ProviderUserID != p.UserID {
			return apperr.NotFound("booking")
		}
		if !CanTransition(b.Status, to, actor) {
			return apperr.Conflict("invalid_transition", fmt.Sprintf("A %s booking cannot be moved to %s by a %s.", b.Status, to, actor))
		}
		if to == StatusInProgress && s.now().Before(b.StartsAt.Add(-2*time.Hour)) {
			return apperr.Conflict("too_early", "You can start a job at most 2 hours before its scheduled time.")
		}
		return s.applyTransition(ctx, tx, b, to, p, reason)
	})
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, p, id)
}

// applyTransition writes the new status, timestamps, history, counters, event and audit entry.
func (s *Service) applyTransition(ctx context.Context, tx pgx.Tx, b *lockedBooking, to Status, p auth.Principal, reason string) error {
	stamp := map[Status]string{
		StatusAccepted: "accepted_at", StatusConfirmed: "confirmed_at", StatusInProgress: "started_at",
		StatusCompleted: "completed_at", StatusCancelled: "cancelled_at",
	}[to]
	var actor *uuid.UUID
	if p.UserID != uuid.Nil {
		actor = &p.UserID
	}
	var err error
	switch {
	case to == StatusCancelled:
		_, err = tx.Exec(ctx, `UPDATE bookings SET status = $2, cancelled_at = now(), cancellation_reason = nullif($3, ''), cancelled_by = $4
			WHERE id = $1`, b.ID, string(to), reason, actor)
	case stamp != "":
		// stamp comes from the fixed map above, never from user input, so concatenation is safe.
		_, err = tx.Exec(ctx, `UPDATE bookings SET status = $2, `+stamp+` = now() WHERE id = $1`, b.ID, string(to))
	default:
		_, err = tx.Exec(ctx, `UPDATE bookings SET status = $2 WHERE id = $1`, b.ID, string(to))
	}
	if err != nil {
		return err
	}
	if to == StatusCompleted {
		if _, err := tx.Exec(ctx, `UPDATE provider_profiles SET completed_bookings = completed_bookings + 1 WHERE id = $1`, b.ProviderID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE services SET booking_count = booking_count + 1 WHERE id = $1`, b.ServiceID); err != nil {
			return err
		}
	}
	if err := insertHistory(ctx, tx, b.ID, b.Status, to, p, reason); err != nil {
		return err
	}
	if err := events.Publish(ctx, tx, events.Event{Type: events.BookingStatusChanged, AggregateType: "booking", AggregateID: b.ID.String(),
		Payload: map[string]any{"booking_id": b.ID, "from": b.Status, "to": to, "customer_id": b.CustomerID,
			"provider_user_id": b.ProviderUserID, "actor_role": actorOf(p), "reason": reason}}); err != nil {
		return err
	}
	return audit.Write(ctx, tx, audit.Entry{ActorID: p.UserID, ActorRole: string(actorOf(p)), Action: "booking." + string(to),
		EntityType: "booking", EntityID: b.ID.String(), Metadata: map[string]any{"from": b.Status, "reason": reason}})
}

// SystemTransition is used by the payment module (accepted → confirmed) and by
// dispute resolution, inside the caller's transaction.
func SystemTransition(ctx context.Context, svc *Service, tx pgx.Tx, id uuid.UUID, to Status, actor auth.Principal, reason string) error {
	b, err := lockBooking(ctx, tx, id)
	if err != nil {
		return err
	}
	if !CanTransition(b.Status, to, actorOf(actor)) {
		return apperr.Conflict("invalid_transition", fmt.Sprintf("booking is %s, cannot move to %s", b.Status, to))
	}
	return svc.applyTransition(ctx, tx, b, to, actor, reason)
}

// Cancel cancels a booking and, for paid bookings, creates the policy refund.
func (s *Service) Cancel(ctx context.Context, p auth.Principal, id uuid.UUID, reason string) (*Booking, error) {
	reason = strings.TrimSpace(reason)
	if len(reason) > 500 {
		return nil, apperr.Validation(map[string]string{"reason": "must be at most 500 characters"})
	}
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		b, err := lockBooking(ctx, tx, id)
		if err != nil {
			return err
		}
		if !b.participant(p) {
			return apperr.NotFound("booking")
		}
		actor := actorOf(p)
		if !CanTransition(b.Status, StatusCancelled, actor) {
			return apperr.Conflict("invalid_transition", fmt.Sprintf("A %s booking cannot be cancelled by a %s.", b.Status, actor))
		}
		if actor == ActorProvider && reason == "" {
			return apperr.Validation(map[string]string{"reason": "is required when a provider cancels"})
		}
		decision := CancellationRefund(b.Status, actor, b.StartsAt, s.now())
		if decision.Percent > 0 {
			if s.refunder == nil {
				return apperr.Internal(fmt.Errorf("refunder not configured"))
			}
			if err := s.refunder.RefundForBooking(ctx, tx, b.ID, decision.Percent, decision.Policy, reason, p); err != nil {
				return err
			}
		}
		return s.applyTransition(ctx, tx, b, StatusCancelled, p, reason)
	})
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, p, id)
}

// Reschedule moves a booking to a new start time (customer only).
func (s *Service) Reschedule(ctx context.Context, p auth.Principal, id uuid.UUID, newStart time.Time) (*Booking, error) {
	if newStart.IsZero() {
		return nil, apperr.Validation(map[string]string{"starts_at": "is required"})
	}
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		b, err := lockBooking(ctx, tx, id)
		if err != nil {
			return err
		}
		if b.CustomerID != p.UserID {
			return apperr.NotFound("booking")
		}
		if b.Status != StatusPending && b.Status != StatusAccepted && b.Status != StatusConfirmed {
			return apperr.Conflict("cannot_reschedule", "Only upcoming bookings can be rescheduled.")
		}
		if b.Status == StatusConfirmed && b.StartsAt.Sub(s.now()) < 24*time.Hour {
			return apperr.Conflict("too_late", "Confirmed bookings can be rescheduled up to 24 hours before the start.")
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM provider_profiles WHERE id = $1 FOR UPDATE`, b.ProviderID); err != nil {
			return err
		}
		duration := b.EndsAt.Sub(b.StartsAt)
		sched, err := LoadSchedule(ctx, tx, b.ProviderID, newStart, b.ID)
		if err != nil {
			return err
		}
		if !sched.Bookable(newStart, duration, s.now()) {
			return errSlotTaken
		}
		_, err = tx.Exec(ctx, `UPDATE bookings SET starts_at = $2, ends_at = $3 WHERE id = $1`, b.ID, newStart.UTC(), newStart.Add(duration).UTC())
		if database.IsExclusionViolation(err) {
			return errSlotTaken
		}
		if err != nil {
			return err
		}
		reason := fmt.Sprintf("rescheduled from %s", b.StartsAt.UTC().Format(time.RFC3339))
		if err := insertHistory(ctx, tx, b.ID, b.Status, b.Status, p, reason); err != nil {
			return err
		}
		return events.Publish(ctx, tx, events.Event{Type: events.BookingRescheduled, AggregateType: "booking", AggregateID: b.ID.String(),
			Payload: map[string]any{"booking_id": b.ID, "customer_id": b.CustomerID, "provider_user_id": b.ProviderUserID,
				"old_start": b.StartsAt, "new_start": newStart.UTC()}})
	})
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, p, id)
}

// ExpireStale is a periodic job: requests the provider ignored and accepted
// bookings that were never paid release their slots.
func (s *Service) ExpireStale(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM bookings
		WHERE (status = 'pending' AND (created_at < now() - interval '24 hours' OR starts_at < now() + interval '30 minutes'))
		   OR (status = 'accepted' AND (accepted_at < now() - interval '24 hours' OR starts_at < now()))
		LIMIT 500`)
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
			b, err := lockBooking(ctx, tx, id)
			if err != nil {
				return err
			}
			if !CanTransition(b.Status, StatusExpired, ActorSystem) {
				return nil // changed concurrently
			}
			return s.applyTransition(ctx, tx, b, StatusExpired, auth.SystemPrincipal, "no action taken in time")
		})
		if err != nil {
			s.log.Error("expire booking", "booking_id", id, "err", err)
			continue
		}
		n++
	}
	return n, nil
}
