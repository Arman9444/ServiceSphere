// Package review handles customer reviews: one per completed booking,
// provider responses, community reports, admin moderation, rating
// aggregates and the AI review analyzer jobs.
package review

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/ai/reviewai"
	"github.com/Arman9444/ServiceSphere/internal/audit"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/events"
	"github.com/Arman9444/ServiceSphere/internal/jobs"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/cache"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
)

const (
	JobAnalyze  = "review.analyze"
	JobBackfill = "review.analyze_backfill"
)

// Review is the API view.
type Review struct {
	ID               uuid.UUID          `json:"id"`
	BookingID        uuid.UUID          `json:"booking_id"`
	ServiceID        uuid.UUID          `json:"service_id"`
	ServiceTitle     string             `json:"service_title"`
	ProviderID       uuid.UUID          `json:"provider_id"`
	ProviderName     string             `json:"provider_name"`
	CustomerName     string             `json:"customer_name"`
	Rating           int                `json:"rating"`
	Comment          string             `json:"comment"`
	Status           string             `json:"status"`
	ProviderResponse *string            `json:"provider_response"`
	RespondedAt      *time.Time         `json:"responded_at"`
	ModerationNote   *string            `json:"moderation_note,omitempty"`
	ReportCount      int                `json:"report_count"`
	CreatedAt        time.Time          `json:"created_at"`
	Analysis         *reviewai.Analysis `json:"analysis"`
}

type Service struct {
	pool     *pgxpool.Pool
	log      *slog.Logger
	cache    cache.Cache
	analyzer *reviewai.Analyzer
}

func NewService(pool *pgxpool.Pool, log *slog.Logger, c cache.Cache, a *reviewai.Analyzer) *Service {
	return &Service{pool: pool, log: log, cache: c, analyzer: a}
}

// The public name is shortened to first name + initial ("Ayesha R.").
const selectReview = `
	SELECT r.id, r.booking_id, r.service_id, s.title, r.provider_id, p.business_name,
	       CASE WHEN position(' ' IN trim(u.full_name)) > 0
	            THEN split_part(trim(u.full_name), ' ', 1) || ' ' || left(split_part(trim(u.full_name), ' ', 2), 1) || '.'
	            ELSE trim(u.full_name) END,
	       r.rating, r.comment, r.status, r.provider_response, r.responded_at, r.moderation_note,
	       (SELECT count(*) FROM review_reports rr WHERE rr.review_id = r.id AND rr.status = 'open')::int,
	       r.created_at,
	       a.sentiment, a.score, a.aspects, a.topics, a.is_complaint, a.summary, a.engine, a.model
	FROM reviews r
	JOIN services s ON s.id = r.service_id
	JOIN provider_profiles p ON p.id = r.provider_id
	JOIN users u ON u.id = r.customer_id
	LEFT JOIN review_analyses a ON a.review_id = r.id `

func scanReview(row pgx.CollectableRow) (Review, error) {
	var rv Review
	var sentiment, summary, engine, model *string
	var score *float64
	var aspects []byte
	var topics []string
	var complaint *bool
	err := row.Scan(&rv.ID, &rv.BookingID, &rv.ServiceID, &rv.ServiceTitle, &rv.ProviderID, &rv.ProviderName, &rv.CustomerName,
		&rv.Rating, &rv.Comment, &rv.Status, &rv.ProviderResponse, &rv.RespondedAt, &rv.ModerationNote, &rv.ReportCount, &rv.CreatedAt,
		&sentiment, &score, &aspects, &topics, &complaint, &summary, &engine, &model)
	if err != nil {
		return rv, err
	}
	if sentiment != nil {
		a := reviewai.Analysis{Sentiment: *sentiment, Score: *score, Topics: topics, IsComplaint: *complaint, Summary: *summary, Engine: *engine, Model: *model}
		_ = jsonUnmarshal(aspects, &a.Aspects)
		if a.Topics == nil {
			a.Topics = []string{}
		}
		rv.Analysis = &a
	}
	return rv, nil
}

func (s *Service) list(ctx context.Context, where, order string, pg httpx.Pagination, args ...any) ([]Review, int64, error) {
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM reviews r `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	n := len(args)
	rows, err := s.pool.Query(ctx, selectReview+where+` ORDER BY `+order+fmt.Sprintf(` LIMIT $%d OFFSET $%d`, n+1, n+2),
		append(args, pg.Limit(), pg.Offset())...)
	if err != nil {
		return nil, 0, err
	}
	list, err := pgx.CollectRows(rows, scanReview)
	if list == nil {
		list = []Review{}
	}
	return list, total, err
}

// publicStatus: a review flagged by three reports stays visible until a
// moderator decides, so reports alone cannot hide a negative review. The
// partial indexes in migration 0007 match this predicate.
const publicStatus = ` r.status IN ('published', 'flagged') `

var sorts = map[string]string{
	"recent": "r.created_at DESC", "rating_high": "r.rating DESC, r.created_at DESC", "rating_low": "r.rating ASC, r.created_at DESC",
}

func (s *Service) ForService(ctx context.Context, serviceID uuid.UUID, sort string, pg httpx.Pagination) ([]Review, int64, error) {
	order, ok := sorts[sort]
	if !ok {
		order = sorts["recent"]
	}
	return s.list(ctx, `WHERE r.service_id = $1 AND`+publicStatus, order+", r.id", pg, serviceID)
}

func (s *Service) ForProvider(ctx context.Context, providerID uuid.UUID, pg httpx.Pagination) ([]Review, int64, error) {
	return s.list(ctx, `WHERE r.provider_id = $1 AND`+publicStatus, "r.created_at DESC, r.id", pg, providerID)
}

func (s *Service) Mine(ctx context.Context, p auth.Principal, pg httpx.Pagination) ([]Review, int64, error) {
	return s.list(ctx, `WHERE r.customer_id = $1`, "r.created_at DESC, r.id", pg, p.UserID)
}

// ProviderInbox lists every review of the provider's business (any status).
func (s *Service) ProviderInbox(ctx context.Context, p auth.Principal, pg httpx.Pagination) ([]Review, int64, error) {
	return s.list(ctx, `WHERE r.provider_id = (SELECT id FROM provider_profiles WHERE user_id = $1)`, "r.created_at DESC, r.id", pg, p.UserID)
}

func (s *Service) AdminList(ctx context.Context, status string, reported bool, pg httpx.Pagination) ([]Review, int64, error) {
	where := `WHERE ($1 = '' OR r.status = $1)`
	if reported {
		where += ` AND EXISTS (SELECT 1 FROM review_reports rr WHERE rr.review_id = r.id AND rr.status = 'open')`
	}
	return s.list(ctx, where, "r.created_at DESC, r.id", pg, status)
}

func (s *Service) get(ctx context.Context, db database.DBTX, id uuid.UUID) (*Review, error) {
	rows, err := db.Query(ctx, selectReview+`WHERE r.id = $1`, id)
	if err != nil {
		return nil, err
	}
	rv, err := pgx.CollectExactlyOneRow(rows, scanReview)
	if database.IsNoRows(err) {
		return nil, apperr.NotFound("review")
	}
	return &rv, err
}

// CreateInput is the body of POST /bookings/{id}/review.
type CreateInput struct {
	Rating  int    `json:"rating"`
	Comment string `json:"comment"`
}

// Create adds the review of a completed booking (one per booking).
func (s *Service) Create(ctx context.Context, p auth.Principal, bookingID uuid.UUID, in CreateInput) (*Review, error) {
	in.Comment = strings.TrimSpace(in.Comment)
	v := validate.New()
	v.Range("rating", int64(in.Rating), 1, 5)
	v.MaxLen("comment", in.Comment, 2000)
	if err := v.Err(); err != nil {
		return nil, err
	}
	var id uuid.UUID
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var status string
		var providerID, serviceID, providerUser uuid.UUID
		err := tx.QueryRow(ctx, `SELECT b.status, b.provider_id, b.service_id, pp.user_id FROM bookings b
			JOIN provider_profiles pp ON pp.id = b.provider_id WHERE b.id = $1 AND b.customer_id = $2 FOR UPDATE OF b`,
			bookingID, p.UserID).Scan(&status, &providerID, &serviceID, &providerUser)
		if database.IsNoRows(err) {
			return apperr.NotFound("booking")
		}
		if err != nil {
			return err
		}
		if status != "completed" {
			return apperr.Conflict("not_reviewable", "You can review a booking after the service is completed.")
		}
		err = tx.QueryRow(ctx, `INSERT INTO reviews (booking_id, customer_id, provider_id, service_id, rating, comment)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, bookingID, p.UserID, providerID, serviceID, in.Rating, in.Comment).Scan(&id)
		if database.IsUniqueViolation(err) {
			return apperr.Conflict("already_reviewed", "You already reviewed this booking.")
		}
		if err != nil {
			return err
		}
		if err := recompute(ctx, tx, providerID, serviceID); err != nil {
			return err
		}
		return events.Publish(ctx, tx, events.Event{Type: events.ReviewCreated, AggregateType: "review", AggregateID: id.String(),
			Payload: map[string]any{"review_id": id, "booking_id": bookingID, "provider_id": providerID, "provider_user_id": providerUser, "rating": in.Rating}})
	})
	if err != nil {
		return nil, err
	}
	return s.get(ctx, s.pool, id)
}

// recompute refreshes the denormalised rating of a service and its provider.
func recompute(ctx context.Context, db database.DBTX, providerID, serviceID uuid.UUID) error {
	if _, err := db.Exec(ctx, `UPDATE services s SET rating_avg = coalesce(x.avg, 0), rating_count = coalesce(x.cnt, 0)
		FROM (SELECT avg(rating) AS avg, count(*) AS cnt FROM reviews r WHERE r.service_id = $1 AND`+publicStatus+`) x
		WHERE s.id = $1`, serviceID); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `UPDATE provider_profiles p SET rating_avg = coalesce(x.avg, 0), rating_count = coalesce(x.cnt, 0)
		FROM (SELECT avg(rating) AS avg, count(*) AS cnt FROM reviews r WHERE r.provider_id = $1 AND`+publicStatus+`) x
		WHERE p.id = $1`, providerID)
	return err
}

// Respond lets the reviewed provider answer publicly (editable).
func (s *Service) Respond(ctx context.Context, p auth.Principal, reviewID uuid.UUID, body string) (*Review, error) {
	body = strings.TrimSpace(body)
	v := validate.New()
	v.Len("body", body, 2, 1000)
	if err := v.Err(); err != nil {
		return nil, err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE reviews SET provider_response = $3, responded_at = now()
		WHERE id = $1 AND provider_id = (SELECT id FROM provider_profiles WHERE user_id = $2)`, reviewID, p.UserID, body)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, apperr.NotFound("review")
	}
	return s.get(ctx, s.pool, reviewID)
}

// Report records a community report; three open reports flag the review for moderators.
func (s *Service) Report(ctx context.Context, p auth.Principal, reviewID uuid.UUID, reason string) error {
	reason = strings.TrimSpace(reason)
	v := validate.New()
	v.Len("reason", reason, 3, 500)
	if err := v.Err(); err != nil {
		return err
	}
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO review_reports (review_id, reporter_id, reason) VALUES ($1, $2, $3)`, reviewID, p.UserID, reason)
		if database.IsUniqueViolation(err) {
			return apperr.Conflict("already_reported", "You already reported this review.")
		}
		if database.IsForeignKeyViolation(err) {
			return apperr.NotFound("review")
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE reviews SET status = 'flagged' WHERE id = $1 AND status = 'published'
			AND (SELECT count(*) FROM review_reports WHERE review_id = $1 AND status = 'open') >= 3`, reviewID)
		return err
	})
}

// Moderate publishes or hides a review (admin), resolving open reports.
func (s *Service) Moderate(ctx context.Context, admin auth.Principal, reviewID uuid.UUID, status, note string) (*Review, error) {
	v := validate.New()
	v.OneOf("status", status, "published", "hidden")
	v.MaxLen("note", note, 1000)
	if status == "hidden" {
		v.Len("note", strings.TrimSpace(note), 3, 1000)
	}
	if err := v.Err(); err != nil {
		return nil, err
	}
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var providerID, serviceID uuid.UUID
		err := tx.QueryRow(ctx, `UPDATE reviews SET status = $2, moderation_note = nullif($3, '') WHERE id = $1 RETURNING provider_id, service_id`,
			reviewID, status, note).Scan(&providerID, &serviceID)
		if database.IsNoRows(err) {
			return apperr.NotFound("review")
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE review_reports SET status = 'resolved' WHERE review_id = $1 AND status = 'open'`, reviewID); err != nil {
			return err
		}
		if err := recompute(ctx, tx, providerID, serviceID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{ActorID: admin.UserID, ActorRole: "admin", Action: "review.moderated", EntityType: "review",
			EntityID: reviewID.String(), Metadata: map[string]any{"status": status, "note": note}})
	})
	if err != nil {
		return nil, err
	}
	return s.get(ctx, s.pool, reviewID)
}

// Insights returns the provider's review dashboard (cached 10 minutes).
func (s *Service) Insights(ctx context.Context, providerID uuid.UUID) (*reviewai.Insights, error) {
	var count int
	var last time.Time
	if err := s.pool.QueryRow(ctx, `SELECT count(*), coalesce(max(r.updated_at), 'epoch') FROM reviews r WHERE r.provider_id = $1`, providerID).
		Scan(&count, &last); err != nil {
		return nil, err
	}
	key := fmt.Sprintf("review:insights:%s:%d:%d", providerID, count, last.Unix())
	return cache.GetJSON(ctx, s.cache, key, 10*time.Minute, func(ctx context.Context) (*reviewai.Insights, error) {
		rows, err := s.pool.Query(ctx, `
			SELECT r.id, r.rating, r.comment, to_char(r.created_at AT TIME ZONE 'Asia/Dhaka', 'YYYY-MM'),
			       a.sentiment, a.score, a.aspects, a.topics, a.is_complaint, a.summary, a.engine, a.model
			FROM reviews r LEFT JOIN review_analyses a ON a.review_id = r.id
			WHERE r.provider_id = $1 AND`+publicStatus+` AND r.created_at > now() - interval '24 months'
			ORDER BY r.created_at DESC LIMIT 500`, providerID)
		if err != nil {
			return nil, err
		}
		in, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (reviewai.ReviewRow, error) {
			var rr reviewai.ReviewRow
			var sentiment, summary, engine, model *string
			var score *float64
			var aspects []byte
			var topics []string
			var complaint *bool
			if err := row.Scan(&rr.ID, &rr.Rating, &rr.Comment, &rr.Month, &sentiment, &score, &aspects, &topics, &complaint, &summary, &engine, &model); err != nil {
				return rr, err
			}
			if sentiment != nil {
				a := reviewai.Analysis{Sentiment: *sentiment, Score: *score, Topics: topics, IsComplaint: *complaint, Summary: *summary, Engine: *engine, Model: *model}
				_ = jsonUnmarshal(aspects, &a.Aspects)
				rr.Analysis = &a
			}
			return rr, nil
		})
		if err != nil {
			return nil, err
		}
		ins := s.analyzer.Summarize(ctx, in)
		return &ins, nil
	})
}

// ---------- jobs ----------

// AnalyzeJob runs the analyzer for one review (from the review.created event).
func (s *Service) AnalyzeJob(ctx context.Context, job jobs.Job) error {
	var env events.Envelope
	if err := job.Decode(&env); err != nil {
		return jobs.Permanent(err)
	}
	id, err := uuid.Parse(env.AggregateID)
	if err != nil {
		return jobs.Permanent(err)
	}
	return s.analyze(ctx, []uuid.UUID{id})
}

// BackfillJob analyzes reviews that have no analysis yet (e.g. seed data).
func (s *Service) BackfillJob(ctx context.Context, _ jobs.Job) error {
	limit := 500
	if s.analyzer.UsesLLM(ctx) {
		limit = 20 // keep API cost and rate limits in check
	}
	rows, err := s.pool.Query(ctx, `SELECT r.id FROM reviews r LEFT JOIN review_analyses a ON a.review_id = r.id
		WHERE a.review_id IS NULL ORDER BY r.created_at DESC LIMIT $1`, limit)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil || len(ids) == 0 {
		return err
	}
	return s.analyze(ctx, ids)
}

func (s *Service) analyze(ctx context.Context, ids []uuid.UUID) error {
	rows, err := s.pool.Query(ctx, `SELECT id, rating, comment FROM reviews WHERE id = ANY($1)`, ids)
	if err != nil {
		return err
	}
	type item struct {
		id      uuid.UUID
		rating  int
		comment string
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (item, error) {
		var it item
		err := r.Scan(&it.id, &it.rating, &it.comment)
		return it, err
	})
	if err != nil {
		return err
	}
	for _, it := range items {
		a := s.analyzer.Analyze(ctx, it.comment, it.rating)
		aspects, _ := jsonMarshal(a.Aspects)
		if _, err := s.pool.Exec(ctx, `INSERT INTO review_analyses (review_id, sentiment, score, aspects, topics, is_complaint, summary, engine, model)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (review_id) DO UPDATE SET sentiment = EXCLUDED.sentiment, score = EXCLUDED.score, aspects = EXCLUDED.aspects,
			  topics = EXCLUDED.topics, is_complaint = EXCLUDED.is_complaint, summary = EXCLUDED.summary, engine = EXCLUDED.engine,
			  model = EXCLUDED.model, analyzed_at = now()`,
			it.id, a.Sentiment, a.Score, aspects, a.Topics, a.IsComplaint, a.Summary, a.Engine, a.Model); err != nil {
			return err
		}
	}
	return nil
}

func jsonUnmarshal(b []byte, v any) error {
	if len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, v)
}

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }
