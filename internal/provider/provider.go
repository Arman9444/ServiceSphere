// Package provider manages provider business profiles, verification documents
// and availability (weekly working hours + date exceptions).
package provider

import (
	"context"
	"fmt"
	"io"
	"slices"
	"sort"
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
	"github.com/Arman9444/ServiceSphere/internal/platform/storage"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
)

type Profile struct {
	ID                  uuid.UUID  `json:"id"`
	UserID              uuid.UUID  `json:"user_id"`
	BusinessName        string     `json:"business_name"`
	Slug                string     `json:"slug"`
	Bio                 string     `json:"bio"`
	City                string     `json:"city"`
	ServiceAreas        []string   `json:"service_areas"`
	YearsExperience     int        `json:"years_experience"`
	Timezone            string     `json:"timezone"`
	VerificationStatus  string     `json:"verification_status"`
	VerifiedAt          *time.Time `json:"verified_at"`
	RatingAvg           float64    `json:"rating_avg"`
	RatingCount         int        `json:"rating_count"`
	CompletedBookings   int        `json:"completed_bookings"`
	MinNoticeMinutes    int        `json:"min_notice_minutes"`
	BookingHorizonDays  int        `json:"booking_horizon_days"`
	SlotIntervalMinutes int        `json:"slot_interval_minutes"`
	OwnerName           string     `json:"owner_name"`
	AvatarURL           *string    `json:"avatar_url"`
	ServiceCount        int        `json:"service_count"`
	MinPriceCents       *int64     `json:"min_price_cents"`
	Categories          []string   `json:"categories"`
	CreatedAt           time.Time  `json:"created_at"`
}

const profileSelect = `
	SELECT p.id, p.user_id, p.business_name, p.slug, p.bio, p.city, p.service_areas, p.years_experience, p.timezone,
	       p.verification_status, p.verified_at, p.rating_avg::float8, p.rating_count, p.completed_bookings,
	       p.min_notice_minutes, p.booking_horizon_days, p.slot_interval_minutes, u.full_name, u.avatar_url,
	       (SELECT count(*) FROM services s WHERE s.provider_id = p.id AND s.status = 'active' AND s.deleted_at IS NULL),
	       (SELECT min(price_cents) FROM services s WHERE s.provider_id = p.id AND s.status = 'active' AND s.deleted_at IS NULL),
	       coalesce((SELECT array_agg(DISTINCT c.name) FROM services s JOIN service_categories c ON c.id = s.category_id
	                 WHERE s.provider_id = p.id AND s.status = 'active' AND s.deleted_at IS NULL), '{}'),
	       p.created_at
	FROM provider_profiles p JOIN users u ON u.id = p.user_id `

func scanProfile(row pgx.Row) (*Profile, error) {
	var p Profile
	err := row.Scan(&p.ID, &p.UserID, &p.BusinessName, &p.Slug, &p.Bio, &p.City, &p.ServiceAreas, &p.YearsExperience, &p.Timezone,
		&p.VerificationStatus, &p.VerifiedAt, &p.RatingAvg, &p.RatingCount, &p.CompletedBookings,
		&p.MinNoticeMinutes, &p.BookingHorizonDays, &p.SlotIntervalMinutes, &p.OwnerName, &p.AvatarURL,
		&p.ServiceCount, &p.MinPriceCents, &p.Categories, &p.CreatedAt)
	if database.IsNoRows(err) {
		return nil, apperr.NotFound("provider")
	}
	return &p, err
}

type Service struct {
	pool    *pgxpool.Pool
	storage *storage.Local
}

func NewService(pool *pgxpool.Pool, st *storage.Local) *Service {
	return &Service{pool: pool, storage: st}
}

// ByUser returns the provider profile owned by a user (the provider's own workspace).
func (s *Service) ByUser(ctx context.Context, userID uuid.UUID) (*Profile, error) {
	return scanProfile(s.pool.QueryRow(ctx, profileSelect+`WHERE p.user_id = $1`, userID))
}

// IDForUser is a cheap lookup used by other modules for ownership checks.
func IDForUser(ctx context.Context, db database.DBTX, userID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := db.QueryRow(ctx, `SELECT id FROM provider_profiles WHERE user_id = $1`, userID).Scan(&id)
	if database.IsNoRows(err) {
		return uuid.Nil, apperr.Forbidden("Provider profile not found for this account.")
	}
	return id, err
}

// Public returns an approved provider by id or slug. Unapproved providers are
// invisible to the public (404), but visible to their owner and admins.
func (s *Service) Public(ctx context.Context, viewer *auth.Principal, idOrSlug string) (*Profile, error) {
	var p *Profile
	var err error
	if id, perr := uuid.Parse(idOrSlug); perr == nil {
		p, err = scanProfile(s.pool.QueryRow(ctx, profileSelect+`WHERE p.id = $1`, id))
	} else {
		p, err = scanProfile(s.pool.QueryRow(ctx, profileSelect+`WHERE p.slug = $1`, idOrSlug))
	}
	if err != nil {
		return nil, err
	}
	if p.VerificationStatus != "approved" {
		if viewer == nil || !(viewer.IsAdmin() || viewer.UserID == p.UserID) {
			return nil, apperr.NotFound("provider")
		}
	}
	return p, nil
}

type ListFilter struct {
	Query, City, Category, Sort string
	MinRating                   float64
	Page                        httpx.Pagination
}

func (s *Service) List(ctx context.Context, f ListFilter) ([]Profile, int64, error) {
	where := `WHERE p.verification_status = 'approved' AND u.status = 'active'
		AND ($1 = '' OR p.business_name ILIKE '%' || $1 || '%' OR p.bio ILIKE '%' || $1 || '%')
		AND ($2 = '' OR lower(p.city) = lower($2) OR lower($2) = ANY(SELECT lower(x) FROM unnest(p.service_areas) x))
		AND ($3 = '' OR EXISTS (SELECT 1 FROM services s JOIN service_categories c ON c.id = s.category_id
		         WHERE s.provider_id = p.id AND s.status = 'active' AND s.deleted_at IS NULL AND c.slug = $3))
		AND p.rating_avg >= $4 `
	order := map[string]string{
		"rating":     "p.rating_avg DESC, p.rating_count DESC",
		"popular":    "p.completed_bookings DESC",
		"newest":     "p.created_at DESC",
		"experience": "p.years_experience DESC",
	}[f.Sort]
	if order == "" {
		// Bayesian-style ordering: rating weighted by confidence (count), so one 5-star review does not top the list.
		order = "(p.rating_avg * p.rating_count + 4.0 * 5) / (p.rating_count + 5) DESC"
	}
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM provider_profiles p JOIN users u ON u.id = p.user_id `+where,
		f.Query, f.City, f.Category, f.MinRating).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, profileSelect+where+` ORDER BY `+order+`, p.id LIMIT $5 OFFSET $6`,
		f.Query, f.City, f.Category, f.MinRating, f.Page.Limit(), f.Page.Offset())
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Profile
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *p)
	}
	return out, total, rows.Err()
}

// Compare returns side-by-side data for 2–4 approved providers.
func (s *Service) Compare(ctx context.Context, ids []uuid.UUID) ([]Profile, error) {
	if len(ids) < 2 || len(ids) > 4 {
		return nil, apperr.Invalid("invalid_compare", "Choose between 2 and 4 providers to compare.")
	}
	rows, err := s.pool.Query(ctx, profileSelect+`WHERE p.id = ANY($1) AND p.verification_status = 'approved'`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Profile
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

type UpdateInput struct {
	BusinessName        *string   `json:"business_name"`
	Bio                 *string   `json:"bio"`
	City                *string   `json:"city"`
	ServiceAreas        *[]string `json:"service_areas"`
	YearsExperience     *int      `json:"years_experience"`
	Timezone            *string   `json:"timezone"`
	MinNoticeMinutes    *int      `json:"min_notice_minutes"`
	BookingHorizonDays  *int      `json:"booking_horizon_days"`
	SlotIntervalMinutes *int      `json:"slot_interval_minutes"`
}

func (s *Service) Update(ctx context.Context, p auth.Principal, in UpdateInput) (*Profile, error) {
	v := validate.New()
	if in.BusinessName != nil {
		v.Len("business_name", *in.BusinessName, 2, 120)
	}
	if in.Bio != nil {
		v.MaxLen("bio", *in.Bio, 2000)
	}
	if in.City != nil {
		v.MaxLen("city", *in.City, 80)
	}
	if in.ServiceAreas != nil {
		v.Check(len(*in.ServiceAreas) <= 20, "service_areas", "at most 20 areas")
	}
	if in.YearsExperience != nil {
		v.Range("years_experience", int64(*in.YearsExperience), 0, 80)
	}
	if in.Timezone != nil {
		_, err := time.LoadLocation(*in.Timezone)
		v.Check(err == nil && *in.Timezone != "", "timezone", "must be an IANA timezone like Asia/Dhaka")
	}
	if in.MinNoticeMinutes != nil {
		v.Range("min_notice_minutes", int64(*in.MinNoticeMinutes), 0, 10080)
	}
	if in.BookingHorizonDays != nil {
		v.Range("booking_horizon_days", int64(*in.BookingHorizonDays), 1, 365)
	}
	if in.SlotIntervalMinutes != nil {
		v.Check(slices.Contains([]int{15, 30, 60}, *in.SlotIntervalMinutes), "slot_interval_minutes", "must be 15, 30 or 60")
	}
	if err := v.Err(); err != nil {
		return nil, err
	}
	_, err := s.pool.Exec(ctx, `UPDATE provider_profiles SET
		business_name = coalesce($2, business_name), bio = coalesce($3, bio), city = coalesce($4, city),
		service_areas = coalesce($5, service_areas), years_experience = coalesce($6, years_experience),
		timezone = coalesce($7, timezone), min_notice_minutes = coalesce($8, min_notice_minutes),
		booking_horizon_days = coalesce($9, booking_horizon_days), slot_interval_minutes = coalesce($10, slot_interval_minutes)
		WHERE user_id = $1`, p.UserID, in.BusinessName, in.Bio, in.City, in.ServiceAreas, in.YearsExperience, in.Timezone,
		in.MinNoticeMinutes, in.BookingHorizonDays, in.SlotIntervalMinutes)
	if err != nil {
		return nil, err
	}
	return s.ByUser(ctx, p.UserID)
}

// ---------- availability ----------

type WeeklyRule struct {
	Weekday int    `json:"weekday"` // 0 = Sunday
	Start   string `json:"start"`   // "09:00"
	End     string `json:"end"`     // "17:30"
}

type Exception struct {
	ID     uuid.UUID `json:"id"`
	Date   string    `json:"date"` // YYYY-MM-DD
	Kind   string    `json:"kind"` // unavailable | custom_hours
	Start  *string   `json:"start"`
	End    *string   `json:"end"`
	Reason string    `json:"reason"`
}

func parseClock(s string) (time.Duration, bool) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, false
	}
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute, true
}

// ValidateRules checks format and rejects overlapping windows on the same weekday.
func ValidateRules(rules []WeeklyRule) error {
	v := validate.New()
	v.Check(len(rules) <= 50, "rules", "at most 50 windows")
	type span struct{ s, e time.Duration }
	byDay := map[int][]span{}
	for i, r := range rules {
		field := fmt.Sprintf("rules[%d]", i)
		st, ok1 := parseClock(r.Start)
		en, ok2 := parseClock(r.End)
		v.Check(r.Weekday >= 0 && r.Weekday <= 6, field+".weekday", "must be 0 (Sunday) to 6 (Saturday)")
		v.Check(ok1 && ok2, field, "times must be HH:MM")
		if ok1 && ok2 {
			v.Check(en > st, field, "end must be after start")
			byDay[r.Weekday] = append(byDay[r.Weekday], span{st, en})
		}
	}
	for day, spans := range byDay {
		sort.Slice(spans, func(i, j int) bool { return spans[i].s < spans[j].s })
		for i := 1; i < len(spans); i++ {
			v.Check(spans[i].s >= spans[i-1].e, fmt.Sprintf("weekday_%d", day), "time windows overlap")
		}
	}
	return v.Err()
}

func (s *Service) Rules(ctx context.Context, providerID uuid.UUID) ([]WeeklyRule, error) {
	rows, err := s.pool.Query(ctx, `SELECT weekday, to_char(start_time, 'HH24:MI'), to_char(end_time, 'HH24:MI')
		FROM provider_availability WHERE provider_id = $1 ORDER BY weekday, start_time`, providerID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (WeeklyRule, error) {
		var w WeeklyRule
		err := r.Scan(&w.Weekday, &w.Start, &w.End)
		return w, err
	})
}

// ReplaceRules swaps the whole weekly schedule atomically.
func (s *Service) ReplaceRules(ctx context.Context, p auth.Principal, rules []WeeklyRule) ([]WeeklyRule, error) {
	if err := ValidateRules(rules); err != nil {
		return nil, err
	}
	pid, err := IDForUser(ctx, s.pool, p.UserID)
	if err != nil {
		return nil, err
	}
	err = database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM provider_availability WHERE provider_id = $1`, pid); err != nil {
			return err
		}
		for _, r := range rules {
			if _, err := tx.Exec(ctx, `INSERT INTO provider_availability (provider_id, weekday, start_time, end_time) VALUES ($1, $2, $3::time, $4::time)`,
				pid, r.Weekday, r.Start, r.End); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.Rules(ctx, pid)
}

func (s *Service) Exceptions(ctx context.Context, providerID uuid.UUID, from time.Time) ([]Exception, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, to_char(date, 'YYYY-MM-DD'), kind, to_char(start_time, 'HH24:MI'), to_char(end_time, 'HH24:MI'), reason
		FROM availability_exceptions WHERE provider_id = $1 AND date >= $2::date ORDER BY date LIMIT 366`, providerID, from.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Exception, error) {
		var e Exception
		err := r.Scan(&e.ID, &e.Date, &e.Kind, &e.Start, &e.End, &e.Reason)
		return e, err
	})
}

func (s *Service) AddException(ctx context.Context, p auth.Principal, e Exception) (*Exception, error) {
	v := validate.New()
	_, derr := time.Parse("2006-01-02", e.Date)
	v.Check(derr == nil, "date", "must be YYYY-MM-DD")
	v.OneOf("kind", e.Kind, "unavailable", "custom_hours")
	v.MaxLen("reason", e.Reason, 200)
	if e.Kind == "custom_hours" {
		st, ok1 := parseClock(deref(e.Start))
		en, ok2 := parseClock(deref(e.End))
		v.Check(ok1 && ok2 && en > st, "start", "custom hours need start < end (HH:MM)")
	} else {
		e.Start, e.End = nil, nil
	}
	if err := v.Err(); err != nil {
		return nil, err
	}
	pid, err := IDForUser(ctx, s.pool, p.UserID)
	if err != nil {
		return nil, err
	}
	err = s.pool.QueryRow(ctx, `INSERT INTO availability_exceptions (provider_id, date, kind, start_time, end_time, reason)
		VALUES ($1, $2::date, $3, $4::time, $5::time, $6)
		ON CONFLICT (provider_id, date) DO UPDATE SET kind = EXCLUDED.kind, start_time = EXCLUDED.start_time,
			end_time = EXCLUDED.end_time, reason = EXCLUDED.reason
		RETURNING id`, pid, e.Date, e.Kind, e.Start, e.End, e.Reason).Scan(&e.ID)
	return &e, err
}

func (s *Service) DeleteException(ctx context.Context, p auth.Principal, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM availability_exceptions WHERE id = $1
		AND provider_id = (SELECT id FROM provider_profiles WHERE user_id = $2)`, id, p.UserID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound("exception")
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ---------- verification ----------

type Document struct {
	ID           uuid.UUID  `json:"id"`
	ProviderID   uuid.UUID  `json:"provider_id"`
	DocumentType string     `json:"document_type"`
	FileName     string     `json:"file_name"`
	ContentType  string     `json:"content_type"`
	SizeBytes    int        `json:"size_bytes"`
	Status       string     `json:"status"`
	ReviewNote   *string    `json:"review_note"`
	ReviewedAt   *time.Time `json:"reviewed_at"`
	CreatedAt    time.Time  `json:"created_at"`
}

const MaxDocumentBytes = 5 << 20

func (s *Service) SubmitDocument(ctx context.Context, p auth.Principal, docType, fileName string, r io.Reader) (*Document, error) {
	v := validate.New()
	v.OneOf("document_type", docType, "national_id", "trade_license", "certificate", "other")
	if err := v.Err(); err != nil {
		return nil, err
	}
	pid, err := IDForUser(ctx, s.pool, p.UserID)
	if err != nil {
		return nil, err
	}
	saved, err := s.storage.Save(storage.Private, r, MaxDocumentBytes, "image/jpeg", "image/png", "application/pdf")
	if err != nil {
		return nil, err
	}
	fileName = strings.TrimSpace(fileName)
	if len(fileName) > 120 {
		fileName = fileName[:120]
	}
	d := Document{ProviderID: pid, DocumentType: docType, FileName: fileName, ContentType: saved.ContentType, SizeBytes: int(saved.Size), Status: "pending"}
	err = database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO provider_verifications (provider_id, document_type, file_key, file_name, content_type, size_bytes)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, created_at`, pid, docType, saved.Key, fileName, saved.ContentType, saved.Size,
		).Scan(&d.ID, &d.CreatedAt); err != nil {
			return err
		}
		// Submitting a document (re)opens review unless the provider is already approved.
		_, err := tx.Exec(ctx, `UPDATE provider_profiles SET verification_status = 'pending'
			WHERE id = $1 AND verification_status IN ('unsubmitted', 'rejected')`, pid)
		return err
	})
	if err != nil {
		_ = s.storage.Delete(storage.Private, saved.Key)
		return nil, err
	}
	return &d, nil
}

func (s *Service) Documents(ctx context.Context, providerID uuid.UUID) ([]Document, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, provider_id, document_type, file_name, content_type, size_bytes, status, review_note, reviewed_at, created_at
		FROM provider_verifications WHERE provider_id = $1 ORDER BY created_at DESC`, providerID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Document, error) {
		var d Document
		err := r.Scan(&d.ID, &d.ProviderID, &d.DocumentType, &d.FileName, &d.ContentType, &d.SizeBytes, &d.Status, &d.ReviewNote, &d.ReviewedAt, &d.CreatedAt)
		return d, err
	})
}

// OpenDocument streams a private document to an admin or to the owning provider.
func (s *Service) OpenDocument(ctx context.Context, p auth.Principal, docID uuid.UUID) (io.ReadCloser, string, error) {
	var key, ct string
	var owner uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT v.file_key, v.content_type, pp.user_id FROM provider_verifications v
		JOIN provider_profiles pp ON pp.id = v.provider_id WHERE v.id = $1`, docID).Scan(&key, &ct, &owner)
	if database.IsNoRows(err) {
		return nil, "", apperr.NotFound("document")
	}
	if err != nil {
		return nil, "", err
	}
	if !p.IsAdmin() && p.UserID != owner {
		return nil, "", apperr.NotFound("document")
	}
	f, err := s.storage.Open(storage.Private, key)
	return f, ct, err
}

type PendingProvider struct {
	Profile
	Documents []Document `json:"documents"`
}

func (s *Service) VerificationQueue(ctx context.Context, status string) ([]PendingProvider, error) {
	if status == "" {
		status = "pending"
	}
	rows, err := s.pool.Query(ctx, profileSelect+`WHERE p.verification_status = $1 ORDER BY p.updated_at LIMIT 100`, status)
	if err != nil {
		return nil, err
	}
	var out []PendingProvider
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, PendingProvider{Profile: *p})
	}
	rows.Close()
	for i := range out {
		docs, err := s.Documents(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Documents = docs
	}
	return out, nil
}

// Decide approves or rejects a provider. Approval makes their active services searchable.
func (s *Service) Decide(ctx context.Context, admin auth.Principal, providerID uuid.UUID, decision, note string) error {
	v := validate.New()
	v.OneOf("decision", decision, "approve", "reject")
	if decision == "reject" {
		v.Len("note", note, 5, 1000)
	}
	if err := v.Err(); err != nil {
		return err
	}
	status := map[string]string{"approve": "approved", "reject": "rejected"}[decision]
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var userID uuid.UUID
		err := tx.QueryRow(ctx, `UPDATE provider_profiles SET verification_status = $2,
			verified_at = CASE WHEN $2 = 'approved' THEN now() ELSE NULL END WHERE id = $1 RETURNING user_id`, providerID, status).Scan(&userID)
		if database.IsNoRows(err) {
			return apperr.NotFound("provider")
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE provider_verifications SET status = $2, reviewer_id = $3, review_note = $4, reviewed_at = now()
			WHERE provider_id = $1 AND status = 'pending'`, providerID, status, admin.UserID, note); err != nil {
			return err
		}
		if err := events.Publish(ctx, tx, events.Event{Type: events.ProviderVerification, AggregateType: "provider", AggregateID: providerID.String(),
			Payload: map[string]any{"provider_id": providerID, "user_id": userID, "status": status, "note": note}}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{ActorID: admin.UserID, ActorRole: "admin", Action: "provider.verification_" + status,
			EntityType: "provider", EntityID: providerID.String(), Metadata: map[string]any{"note": note}})
	})
}
