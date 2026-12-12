package llm

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Features that can be switched on/off by an admin (ai_settings "features").
// Most gate LLM use (Enabled). "search" and "recommendations" use no LLM: they
// gate embedding-based matching (semantic search; personalised content and
// collaborative recommendations) and are read with FeatureOn.
var Features = []string{
	"assistant", "search", "recommendations", "review_analysis", "knowledge", "support_triage",
	"service_description", "provider_insights", "dispute_brief",
}

// Limits are admin-tunable guard rails (ai_settings "limits").
type Limits struct {
	UserDailyRequests int     `json:"daily_user_requests"`
	UserDailyTokens   int     `json:"daily_user_tokens"`
	DailyBudgetUSD    float64 `json:"daily_budget_usd"`
}

// Settings is the admin-editable AI configuration.
type Settings struct {
	Features map[string]bool `json:"features"`
	Limits   Limits          `json:"limits"`
}

// RouterConfig comes from environment variables.
type RouterConfig struct {
	Timeout    time.Duration
	MaxRetries int
	Defaults   Limits
}

// Router is the only way business code reaches an LLM. It enforces:
// feature switches, per-user daily quotas, a global daily budget, a timeout
// per attempt, retries with backoff on transient errors, fallback to a
// second provider, and a usage log row for every call (ai_usage_logs).
type Router struct {
	pool     *pgxpool.Pool
	log      *slog.Logger
	primary  Client
	fallback Client
	cfg      RouterConfig

	mu         sync.Mutex
	settings   *Settings
	settingsAt time.Time
	spentAt    time.Time
	spent      float64
}

func NewRouter(pool *pgxpool.Pool, log *slog.Logger, primary, fallback Client, cfg RouterConfig) *Router {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	return &Router{pool: pool, log: log, primary: primary, fallback: fallback, cfg: cfg}
}

// Provider returns the primary provider name, or "none".
func (r *Router) Provider() string {
	if r == nil || r.primary == nil {
		return "none"
	}
	return r.primary.Name()
}

// Model returns the primary model, or "".
func (r *Router) Model() string {
	if r == nil || r.primary == nil {
		return ""
	}
	return r.primary.Model()
}

// Settings returns the current admin settings (cached for 30 s).
func (r *Router) Settings(ctx context.Context) Settings {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.settings != nil && time.Since(r.settingsAt) < 30*time.Second {
		return *r.settings
	}
	s := Settings{Features: map[string]bool{}, Limits: r.cfg.Defaults}
	for _, f := range Features {
		s.Features[f] = true
	}
	if r.pool != nil {
		rows, err := r.pool.Query(ctx, `SELECT key, value FROM ai_settings WHERE key IN ('features', 'limits')`)
		if err == nil {
			for rows.Next() {
				var k string
				var v []byte
				if rows.Scan(&k, &v) == nil {
					switch k {
					case "features":
						var m map[string]bool
						if json.Unmarshal(v, &m) == nil {
							for f, on := range m {
								s.Features[f] = on
							}
						}
					case "limits":
						_ = json.Unmarshal(v, &s.Limits)
					}
				}
			}
			rows.Close()
		}
	}
	r.settings, r.settingsAt = &s, time.Now()
	return s
}

// SaveSettings persists admin changes and clears the cache.
func (r *Router) SaveSettings(ctx context.Context, s Settings, by uuid.UUID) error {
	for k, v := range map[string]any{"features": s.Features, "limits": s.Limits} {
		b, _ := json.Marshal(v)
		if _, err := r.pool.Exec(ctx, `INSERT INTO ai_settings (key, value, updated_by) VALUES ($1, $2, $3)
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = now()`, k, b, by); err != nil {
			return err
		}
	}
	r.mu.Lock()
	r.settings = nil
	r.mu.Unlock()
	return nil
}

// FeatureOn reports only the admin switch for feature (default on). Unlike
// Enabled it does not need an LLM provider or budget; it is for features
// that have no LLM path.
func (r *Router) FeatureOn(ctx context.Context, feature string) bool {
	if r == nil {
		return true
	}
	on, ok := r.Settings(ctx).Features[feature]
	return !ok || on
}

// Enabled reports whether an LLM may be used for feature right now.
func (r *Router) Enabled(ctx context.Context, feature string) bool {
	if r == nil || r.primary == nil {
		return false
	}
	s := r.Settings(ctx)
	if on, ok := s.Features[feature]; ok && !on {
		return false
	}
	return r.spentToday(ctx) < s.Limits.DailyBudgetUSD
}

func (r *Router) spentToday(ctx context.Context) float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.spentAt) < 30*time.Second {
		return r.spent
	}
	var micros int64
	if r.pool != nil {
		_ = r.pool.QueryRow(ctx, `SELECT coalesce(sum(cost_micros), 0) FROM ai_usage_logs WHERE created_at >= date_trunc('day', now())`).Scan(&micros)
	}
	r.spent, r.spentAt = float64(micros)/1e6, time.Now()
	return r.spent
}

// checkQuota enforces the per-user daily request and token limits.
func (r *Router) checkQuota(ctx context.Context, userID *uuid.UUID) error {
	if userID == nil || r.pool == nil {
		return nil
	}
	lim := r.Settings(ctx).Limits
	var n, tokens int
	err := r.pool.QueryRow(ctx, `SELECT count(*), coalesce(sum(input_tokens + output_tokens), 0) FROM ai_usage_logs
		WHERE user_id = $1 AND engine = 'llm' AND created_at >= date_trunc('day', now())`, *userID).Scan(&n, &tokens)
	if err != nil {
		return err
	}
	if (lim.UserDailyRequests > 0 && n >= lim.UserDailyRequests) || (lim.UserDailyTokens > 0 && tokens >= lim.UserDailyTokens) {
		return ErrQuota
	}
	return nil
}

// Generate runs a non-streaming call.
func (r *Router) Generate(ctx context.Context, userID *uuid.UUID, req Request) (*Response, error) {
	return r.run(ctx, userID, req, nil)
}

// Stream runs a streaming call. Retries/fallback only happen before the
// first text fragment was delivered, so the user never sees duplicated text.
func (r *Router) Stream(ctx context.Context, userID *uuid.UUID, req Request, onDelta func(string)) (*Response, error) {
	if onDelta == nil {
		onDelta = func(string) {}
	}
	return r.run(ctx, userID, req, onDelta)
}

func (r *Router) run(ctx context.Context, userID *uuid.UUID, req Request, onDelta func(string)) (*Response, error) {
	if !r.Enabled(ctx, req.Feature) {
		return nil, ErrUnavailable
	}
	if err := r.checkQuota(ctx, userID); err != nil {
		if errors.Is(err, ErrQuota) {
			r.logUsage(ctx, userID, req.Feature, r.primary, nil, 0, "quota_exceeded", "quota")
		}
		return nil, err
	}
	clients := []Client{r.primary}
	if r.fallback != nil {
		clients = append(clients, r.fallback)
	}
	var lastErr error
	for ci, c := range clients {
		streamed := false
		wrapped := onDelta
		if onDelta != nil {
			wrapped = func(s string) { streamed = true; onDelta(s) }
		}
		for attempt := 0; attempt <= r.cfg.MaxRetries; attempt++ {
			start := time.Now()
			actx, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
			var resp *Response
			var err error
			if wrapped != nil {
				resp, err = c.Stream(actx, req, wrapped)
			} else {
				resp, err = c.Generate(actx, req)
			}
			cancel()
			latency := time.Since(start)
			if err == nil {
				if resp.Usage.InputTokens == 0 && resp.Usage.OutputTokens == 0 {
					resp.Usage = estimateUsage(req, resp)
				}
				status := "ok"
				if ci > 0 {
					status = "fallback"
				}
				r.logUsage(ctx, userID, req.Feature, c, &resp.Usage, latency, status, "")
				return resp, nil
			}
			lastErr = err
			code := "error"
			var ae *APIError
			if errors.As(err, &ae) {
				code = "http_" + itoa(ae.Status)
			} else if errors.Is(err, context.DeadlineExceeded) {
				code = "timeout"
			}
			r.logUsage(ctx, userID, req.Feature, c, nil, latency, "error", code)
			r.log.Warn("llm call failed", "provider", c.Name(), "feature", req.Feature, "attempt", attempt+1, "err", err)
			if ctx.Err() != nil || streamed || !isRetryable(err) || attempt == r.cfg.MaxRetries {
				break
			}
			backoff := time.Duration(500*(1<<attempt))*time.Millisecond + time.Duration(rand.IntN(250))*time.Millisecond
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if streamed || ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}

func estimateUsage(req Request, resp *Response) Usage {
	in := EstimateTokens(req.System)
	for _, m := range req.Messages {
		in += EstimateTokens(m.Content)
	}
	out := EstimateTokens(resp.Text)
	for _, tc := range resp.ToolCalls {
		out += EstimateTokens(string(tc.Arguments))
	}
	return Usage{InputTokens: in, OutputTokens: out}
}

func (r *Router) logUsage(ctx context.Context, userID *uuid.UUID, feature string, c Client, u *Usage, latency time.Duration, status, code string) {
	if r.pool == nil {
		return
	}
	var in, out int
	var cost int64
	provider, model := "", ""
	if c != nil {
		provider, model = c.Name(), c.Model()
	}
	if u != nil {
		in, out, cost = u.InputTokens, u.OutputTokens, CostMicros(model, *u)
	}
	_, err := r.pool.Exec(context.WithoutCancel(ctx), `INSERT INTO ai_usage_logs
		(user_id, feature, engine, provider, model, input_tokens, output_tokens, cost_micros, latency_ms, status, error_code)
		VALUES ($1, $2, 'llm', $3, $4, $5, $6, $7, $8, $9, $10)`,
		userID, feature, provider, model, in, out, cost, latency.Milliseconds(), status, code)
	if err != nil {
		r.log.Warn("ai usage log failed", "err", err)
	}
}

// LogBaseline records that a feature answered with its deterministic engine,
// so the admin dashboard can show llm vs baseline share honestly.
func (r *Router) LogBaseline(ctx context.Context, userID *uuid.UUID, feature, reason string) {
	if r == nil || r.pool == nil {
		return
	}
	_, _ = r.pool.Exec(context.WithoutCancel(ctx), `INSERT INTO ai_usage_logs (user_id, feature, engine, status, error_code)
		VALUES ($1, $2, 'baseline', 'ok', $3)`, userID, feature, reason)
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
