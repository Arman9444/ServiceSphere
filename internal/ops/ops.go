// Package ops holds administrator operations: AI usage overview and
// settings, the evaluation suite, audit log, job queue, system status and
// announcements.
package ops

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

	"github.com/Arman9444/ServiceSphere/internal/ai/eval"
	"github.com/Arman9444/ServiceSphere/internal/ai/llm"
	"github.com/Arman9444/ServiceSphere/internal/audit"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
)

// Version is set at build time: -ldflags "-X github.com/Arman9444/ServiceSphere/internal/ops.Version=v1.2.3".
var Version = "dev"

type Service struct {
	pool      *pgxpool.Pool
	log       *slog.Logger
	ai        *llm.Router
	embedder  string
	pgvector  bool
	evalDeps  eval.Deps
	redisPing func(ctx context.Context) error // nil when Redis is not configured
	started   time.Time
}

func NewService(pool *pgxpool.Pool, log *slog.Logger, ai *llm.Router, embedder string, pgvector bool, evalDeps eval.Deps, redisPing func(context.Context) error) *Service {
	return &Service{pool: pool, log: log, ai: ai, embedder: embedder, pgvector: pgvector, evalDeps: evalDeps, redisPing: redisPing, started: time.Now()}
}

// ---------- AI overview ----------

type UsagePoint struct {
	Date      string  `json:"date"`
	Requests  int     `json:"requests"`
	Tokens    int64   `json:"tokens"`
	CostUSD   float64 `json:"cost_usd"`
	Fallbacks int     `json:"fallbacks"`
}

type FeatureUsage struct {
	Feature  string `json:"feature"`
	Requests int    `json:"requests"`
	LLM      int    `json:"llm"`
	Baseline int    `json:"baseline"`
	Errors   int    `json:"errors"`
}

type Overview struct {
	Providers       map[string]any   `json:"providers"`
	UsageToday      map[string]any   `json:"usage_today"`
	UsageSeries     []UsagePoint     `json:"usage_series"`
	ByFeature       []FeatureUsage   `json:"by_feature"`
	ReviewSentiment map[string]int   `json:"review_sentiment"`
	TopAspects      []map[string]any `json:"top_aspects"`
	OpenFraudFlags  int              `json:"open_fraud_flags"`
	ChurnAtRisk     int              `json:"churn_at_risk"`
	ToolCalls       map[string]int   `json:"tool_calls_7d"`
	LatestEval      *eval.Report     `json:"latest_eval"`
	Features        map[string]bool  `json:"features"`
}

func (s *Service) Overview(ctx context.Context) (*Overview, error) {
	o := &Overview{
		Providers:       map[string]any{"chat": s.ai.Provider(), "model": s.ai.Model(), "embeddings": s.embedder, "pgvector": s.pgvector},
		ReviewSentiment: map[string]int{"positive": 0, "neutral": 0, "negative": 0},
		ToolCalls:       map[string]int{},
		Features:        s.ai.Settings(ctx).Features,
	}
	var req int
	var tokens int64
	var cost int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE engine = 'llm'), coalesce(sum(input_tokens + output_tokens), 0), coalesce(sum(cost_micros), 0)
		FROM ai_usage_logs WHERE created_at >= date_trunc('day', now())`).Scan(&req, &tokens, &cost); err != nil {
		return nil, err
	}
	o.UsageToday = map[string]any{"requests": req, "tokens": tokens, "cost_usd": float64(cost) / 1e6}

	rows, err := s.pool.Query(ctx, `
		SELECT to_char(d, 'YYYY-MM-DD'), count(l.id) FILTER (WHERE l.engine = 'llm'), coalesce(sum(l.input_tokens + l.output_tokens), 0),
		       coalesce(sum(l.cost_micros), 0), count(l.id) FILTER (WHERE l.status = 'fallback' OR l.engine = 'baseline')
		FROM generate_series(current_date - 13, current_date, interval '1 day') d
		LEFT JOIN ai_usage_logs l ON l.created_at >= d AND l.created_at < d + interval '1 day'
		GROUP BY d ORDER BY d`)
	if err != nil {
		return nil, err
	}
	o.UsageSeries, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (UsagePoint, error) {
		var p UsagePoint
		var c int64
		err := r.Scan(&p.Date, &p.Requests, &p.Tokens, &c, &p.Fallbacks)
		p.CostUSD = float64(c) / 1e6
		return p, err
	})
	if err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `
		SELECT feature, count(*), count(*) FILTER (WHERE engine = 'llm'), count(*) FILTER (WHERE engine = 'baseline'),
		       count(*) FILTER (WHERE status IN ('error', 'quota_exceeded'))
		FROM ai_usage_logs WHERE created_at > now() - interval '30 days' GROUP BY feature ORDER BY 2 DESC`)
	if err != nil {
		return nil, err
	}
	o.ByFeature, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (FeatureUsage, error) {
		var f FeatureUsage
		return f, r.Scan(&f.Feature, &f.Requests, &f.LLM, &f.Baseline, &f.Errors)
	})
	if err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `SELECT a.sentiment, count(*) FROM review_analyses a JOIN reviews r ON r.id = a.review_id
		WHERE r.created_at > now() - interval '90 days' GROUP BY a.sentiment`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			rows.Close()
			return nil, err
		}
		o.ReviewSentiment[k] = n
	}
	rows.Close()

	rows, err = s.pool.Query(ctx, `
		SELECT x->>'aspect', round(avg((x->>'score')::float8)::numeric, 2)::float8, count(*)
		FROM review_analyses a JOIN reviews r ON r.id = a.review_id, jsonb_array_elements(a.aspects) x
		WHERE r.created_at > now() - interval '90 days' GROUP BY 1 ORDER BY count(*) DESC LIMIT 8`)
	if err != nil {
		return nil, err
	}
	o.TopAspects = []map[string]any{}
	for rows.Next() {
		var a string
		var sc float64
		var n int
		if err := rows.Scan(&a, &sc, &n); err != nil {
			rows.Close()
			return nil, err
		}
		o.TopAspects = append(o.TopAspects, map[string]any{"aspect": a, "score": sc, "mentions": n})
	}
	rows.Close()

	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM fraud_flags WHERE status = 'open'`).Scan(&o.OpenFraudFlags); err != nil {
		return nil, err
	}
	// Platform-wide churn: repeat customers whose silence is more than twice
	// their usual gap between bookings (and at least 45 days).
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM (
			SELECT customer_id, max(starts_at) AS last_at,
			       (max(starts_at) - min(starts_at)) / nullif(count(*) - 1, 0) AS gap
			FROM bookings WHERE status = 'completed' GROUP BY customer_id HAVING count(*) >= 2) c
		WHERE now() - last_at > greatest(interval '45 days', 2 * gap)`).Scan(&o.ChurnAtRisk); err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `SELECT status, count(*) FROM ai_tool_calls WHERE created_at > now() - interval '7 days' GROUP BY status`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k string
		var n int
		if rows.Scan(&k, &n) == nil {
			o.ToolCalls[k] = n
		}
	}
	rows.Close()
	o.LatestEval, _ = s.LatestEval(ctx)
	return o, nil
}

// ---------- AI settings ----------

type SettingsView struct {
	Features          map[string]bool `json:"features"`
	DailyUserRequests int             `json:"daily_user_requests"`
	DailyUserTokens   int             `json:"daily_user_tokens"`
	DailyBudgetUSD    float64         `json:"daily_budget_usd"`
	MonthlyBudgetUSD  float64         `json:"monthly_budget_usd"`
	Available         []string        `json:"available_features"`
	Provider          string          `json:"provider"`
	Model             string          `json:"model"`
}

type SettingsInput struct {
	Features          map[string]bool `json:"features"`
	DailyUserRequests *int            `json:"daily_user_requests"`
	DailyUserTokens   *int            `json:"daily_user_tokens"`
	DailyBudgetUSD    *float64        `json:"daily_budget_usd"`
	MonthlyBudgetUSD  *float64        `json:"monthly_budget_usd"`
}

func (s *Service) Settings(ctx context.Context) SettingsView {
	st := s.ai.Settings(ctx)
	feats := map[string]bool{}
	for k, v := range st.Features {
		feats[k] = v
	}
	return SettingsView{Features: feats, DailyUserRequests: st.Limits.UserDailyRequests, DailyUserTokens: st.Limits.UserDailyTokens,
		DailyBudgetUSD: st.Limits.DailyBudgetUSD, MonthlyBudgetUSD: round2(st.Limits.DailyBudgetUSD * 30),
		Available: llm.Features, Provider: s.ai.Provider(), Model: s.ai.Model()}
}

func (s *Service) SaveSettings(ctx context.Context, admin auth.Principal, in SettingsInput) (SettingsView, error) {
	cur := s.ai.Settings(ctx)
	next := llm.Settings{Features: map[string]bool{}, Limits: cur.Limits}
	for k, v := range cur.Features {
		next.Features[k] = v
	}
	v := validate.New()
	for k, on := range in.Features {
		if !contains(llm.Features, k) {
			v.Check(false, "features."+k, "unknown feature")
			continue
		}
		next.Features[k] = on
	}
	if in.DailyUserRequests != nil {
		v.Range("daily_user_requests", int64(*in.DailyUserRequests), 0, 100_000)
		next.Limits.UserDailyRequests = *in.DailyUserRequests
	}
	if in.DailyUserTokens != nil {
		v.Range("daily_user_tokens", int64(*in.DailyUserTokens), 0, 100_000_000)
		next.Limits.UserDailyTokens = *in.DailyUserTokens
	}
	switch {
	case in.DailyBudgetUSD != nil:
		v.Check(*in.DailyBudgetUSD >= 0 && *in.DailyBudgetUSD <= 10_000, "daily_budget_usd", "must be between 0 and 10000")
		next.Limits.DailyBudgetUSD = *in.DailyBudgetUSD
	case in.MonthlyBudgetUSD != nil:
		v.Check(*in.MonthlyBudgetUSD >= 0 && *in.MonthlyBudgetUSD <= 300_000, "monthly_budget_usd", "must be between 0 and 300000")
		next.Limits.DailyBudgetUSD = round2(*in.MonthlyBudgetUSD / 30)
	}
	if err := v.Err(); err != nil {
		return SettingsView{}, err
	}
	if err := s.ai.SaveSettings(ctx, next, admin.UserID); err != nil {
		return SettingsView{}, err
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{ActorID: admin.UserID, ActorRole: string(admin.Role), Action: "ai.settings_updated",
		EntityType: "ai_settings", EntityID: "global", Metadata: map[string]any{"features": next.Features, "limits": next.Limits}})
	return s.Settings(ctx), nil
}

// ---------- evaluation ----------

const evalKey = "eval_latest"

// EvalDeps exposes the evaluation dependencies for the aieval command.
func (s *Service) EvalDeps() eval.Deps { return s.evalDeps }

func (s *Service) RunEval(ctx context.Context, admin auth.Principal) (*eval.Report, error) {
	r := eval.Run(ctx, s.evalDeps)
	raw, _ := json.Marshal(r)
	if _, err := s.pool.Exec(ctx, `INSERT INTO ai_settings (key, value, updated_by) VALUES ($1, $2, $3)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = now()`, evalKey, raw, admin.UserID); err != nil {
		return nil, err
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{ActorID: admin.UserID, ActorRole: string(admin.Role), Action: "ai.eval_run",
		EntityType: "ai_eval", EntityID: r.ID.String(), Metadata: map[string]any{"passed": r.Passed, "engine": r.Engine}})
	return r, nil
}

func (s *Service) LatestEval(ctx context.Context) (*eval.Report, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM ai_settings WHERE key = $1`, evalKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r eval.Report
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// ---------- audit log ----------

func (s *Service) AuditLogs(ctx context.Context, action, entityType, entityID string, actor *uuid.UUID, pg httpx.Pagination) ([]audit.Log, int64, error) {
	return audit.List(ctx, s.pool, audit.Filter{Action: action, EntityType: entityType, EntityID: entityID, ActorID: actor, Limit: pg.Limit(), Offset: pg.Offset()})
}

// ---------- jobs ----------

type Job struct {
	ID          int64      `json:"id"`
	Kind        string     `json:"kind"`
	Status      string     `json:"status"`
	Attempts    int        `json:"attempts"`
	MaxAttempts int        `json:"max_attempts"`
	RunAt       time.Time  `json:"run_at"`
	LastError   *string    `json:"last_error"`
	CreatedAt   time.Time  `json:"created_at"`
	CompletedAt *time.Time `json:"completed_at"`
}

// Jobs lists the queue. status: dead | failed (queued for retry after an error) | pending | running | done.
func (s *Service) Jobs(ctx context.Context, status, kind string, pg httpx.Pagination) ([]Job, int64, error) {
	cond := map[string]string{
		"":        "TRUE",
		"dead":    "status = 'dead'",
		"failed":  "status = 'queued' AND last_error IS NOT NULL",
		"pending": "status = 'queued'",
		"queued":  "status = 'queued'",
		"running": "status = 'running'",
		"done":    "status = 'done'",
	}[status]
	if cond == "" {
		return nil, 0, apperr.Validation(map[string]string{"status": "must be one of dead, failed, pending, running, done"})
	}
	where := ` WHERE ` + cond + ` AND ($1 = '' OR kind = $1)`
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM jobs`+where, kind).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id, kind, status, attempts, max_attempts, run_at, last_error, created_at, completed_at FROM jobs`+where+
		` ORDER BY id DESC LIMIT $2 OFFSET $3`, kind, pg.Limit(), pg.Offset())
	if err != nil {
		return nil, 0, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Job, error) {
		var j Job
		return j, r.Scan(&j.ID, &j.Kind, &j.Status, &j.Attempts, &j.MaxAttempts, &j.RunAt, &j.LastError, &j.CreatedAt, &j.CompletedAt)
	})
	return out, total, err
}

// RetryJob puts a dead (or failing) job back in the queue with fresh attempts.
func (s *Service) RetryJob(ctx context.Context, admin auth.Principal, id int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE jobs SET status = 'queued', attempts = 0, run_at = now(), locked_at = NULL, locked_by = NULL
		WHERE id = $1 AND (status = 'dead' OR (status = 'queued' AND last_error IS NOT NULL))`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.Conflict("job_not_retryable", "Only dead or failing jobs can be retried.")
	}
	return audit.Write(ctx, s.pool, audit.Entry{ActorID: admin.UserID, ActorRole: string(admin.Role), Action: "job.retried",
		EntityType: "job", EntityID: fmt.Sprint(id)})
}

// ---------- system ----------

func (s *Service) System(ctx context.Context) map[string]any {
	st := s.pool.Stat()
	out := map[string]any{
		"version":        Version,
		"uptime_seconds": int(time.Since(s.started).Seconds()),
		"database": map[string]any{"status": "ok", "total_conns": st.TotalConns(), "idle_conns": st.IdleConns(), "acquired_conns": st.AcquiredConns(),
			"max_conns": st.MaxConns(), "acquire_count": st.AcquireCount(), "empty_acquire_count": st.EmptyAcquireCount()},
		"ai": map[string]any{"provider": s.ai.Provider(), "model": s.ai.Model(), "embeddings": s.embedder, "pgvector": s.pgvector},
	}
	pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := s.pool.Ping(pctx); err != nil {
		out["database"].(map[string]any)["status"] = "unavailable"
	}
	queue := map[string]int{"queued": 0, "running": 0, "dead": 0, "failing": 0}
	rows, err := s.pool.Query(ctx, `SELECT status, count(*), count(*) FILTER (WHERE last_error IS NOT NULL) FROM jobs WHERE status <> 'done' GROUP BY status`)
	if err == nil {
		for rows.Next() {
			var k string
			var n, failing int
			if rows.Scan(&k, &n, &failing) == nil {
				queue[k] = n
				if k == "queued" {
					queue["failing"] = failing
				}
			}
		}
		rows.Close()
	}
	out["queue"] = queue
	var lag *float64
	_ = s.pool.QueryRow(ctx, `SELECT extract(epoch FROM now() - min(created_at))::float8 FROM outbox_events WHERE dispatched_at IS NULL`).Scan(&lag)
	if lag == nil {
		out["outbox_lag_seconds"] = 0
	} else {
		out["outbox_lag_seconds"] = int(*lag)
	}
	switch {
	case s.redisPing == nil:
		out["redis"] = "disabled"
	case s.redisPing(pctx) != nil:
		out["redis"] = "unavailable"
	default:
		out["redis"] = "ok"
	}
	return out
}

// ---------- announcements ----------

type Announcement struct {
	ID        uuid.UUID  `json:"id"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	Audience  string     `json:"audience"`
	IsActive  bool       `json:"is_active"`
	StartsAt  time.Time  `json:"starts_at"`
	EndsAt    *time.Time `json:"ends_at"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

type AnnouncementInput struct {
	Title    *string    `json:"title"`
	Body     *string    `json:"body"`
	Audience *string    `json:"audience"`
	IsActive *bool      `json:"is_active"`
	StartsAt *time.Time `json:"starts_at"`
	EndsAt   *time.Time `json:"ends_at"`
}

const annSelect = `SELECT id, title, body, audience, is_active, starts_at, ends_at, created_at, updated_at FROM announcements `

func scanAnn(r pgx.CollectableRow) (Announcement, error) {
	var a Announcement
	return a, r.Scan(&a.ID, &a.Title, &a.Body, &a.Audience, &a.IsActive, &a.StartsAt, &a.EndsAt, &a.CreatedAt, &a.UpdatedAt)
}

// ActiveAnnouncements returns what the caller should see now.
func (s *Service) ActiveAnnouncements(ctx context.Context, role auth.Role) ([]Announcement, error) {
	rows, err := s.pool.Query(ctx, annSelect+`WHERE is_active AND starts_at <= now() AND (ends_at IS NULL OR ends_at > now())
		AND (audience = 'all' OR audience = $1) ORDER BY starts_at DESC LIMIT 10`, string(role))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanAnn)
}

func (s *Service) Announcements(ctx context.Context, pg httpx.Pagination) ([]Announcement, int64, error) {
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM announcements`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, annSelect+`ORDER BY created_at DESC LIMIT $1 OFFSET $2`, pg.Limit(), pg.Offset())
	if err != nil {
		return nil, 0, err
	}
	out, err := pgx.CollectRows(rows, scanAnn)
	return out, total, err
}

func validateAnn(in AnnouncementInput, creating bool) error {
	v := validate.New()
	if creating || in.Title != nil {
		v.Len("title", strings.TrimSpace(deref(in.Title)), 3, 160)
	}
	if creating || in.Body != nil {
		v.Len("body", strings.TrimSpace(deref(in.Body)), 1, 4000)
	}
	if in.Audience != nil {
		v.OneOf("audience", *in.Audience, "all", "customer", "provider")
	}
	if in.EndsAt != nil && in.StartsAt != nil {
		v.Check(in.EndsAt.After(*in.StartsAt), "ends_at", "must be after starts_at")
	}
	return v.Err()
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (s *Service) CreateAnnouncement(ctx context.Context, admin auth.Principal, in AnnouncementInput) (*Announcement, error) {
	if err := validateAnn(in, true); err != nil {
		return nil, err
	}
	aud := "all"
	if in.Audience != nil {
		aud = *in.Audience
	}
	active := true
	if in.IsActive != nil {
		active = *in.IsActive
	}
	start := time.Now()
	if in.StartsAt != nil {
		start = *in.StartsAt
	}
	rows, err := s.pool.Query(ctx, `INSERT INTO announcements (title, body, audience, is_active, starts_at, ends_at, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id, title, body, audience, is_active, starts_at, ends_at, created_at, updated_at`,
		strings.TrimSpace(*in.Title), strings.TrimSpace(*in.Body), aud, active, start, in.EndsAt, admin.UserID)
	if err != nil {
		return nil, err
	}
	a, err := pgx.CollectExactlyOneRow(rows, scanAnn)
	if err != nil {
		return nil, err
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{ActorID: admin.UserID, ActorRole: string(admin.Role), Action: "announcement.created",
		EntityType: "announcement", EntityID: a.ID.String(), Metadata: map[string]any{"title": a.Title, "audience": a.Audience}})
	return &a, nil
}

func (s *Service) UpdateAnnouncement(ctx context.Context, admin auth.Principal, id uuid.UUID, in AnnouncementInput) (*Announcement, error) {
	if err := validateAnn(in, false); err != nil {
		return nil, err
	}
	var title, body *string
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		title = &t
	}
	if in.Body != nil {
		b := strings.TrimSpace(*in.Body)
		body = &b
	}
	rows, err := s.pool.Query(ctx, `UPDATE announcements SET title = coalesce($2, title), body = coalesce($3, body),
		audience = coalesce($4, audience), is_active = coalesce($5, is_active), starts_at = coalesce($6, starts_at), ends_at = coalesce($7, ends_at)
		WHERE id = $1 RETURNING id, title, body, audience, is_active, starts_at, ends_at, created_at, updated_at`,
		id, title, body, in.Audience, in.IsActive, in.StartsAt, in.EndsAt)
	if err != nil {
		return nil, err
	}
	a, err := pgx.CollectExactlyOneRow(rows, scanAnn)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("announcement")
	}
	if err != nil {
		return nil, err
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{ActorID: admin.UserID, ActorRole: string(admin.Role), Action: "announcement.updated",
		EntityType: "announcement", EntityID: id.String()})
	return &a, nil
}

func (s *Service) DeleteAnnouncement(ctx context.Context, admin auth.Principal, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM announcements WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound("announcement")
	}
	return audit.Write(ctx, s.pool, audit.Entry{ActorID: admin.UserID, ActorRole: string(admin.Role), Action: "announcement.deleted",
		EntityType: "announcement", EntityID: id.String()})
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func round2(f float64) float64 { return float64(int64(f*100+0.5)) / 100 }
