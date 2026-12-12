// Package analytics serves the customer, provider and admin dashboards and the
// predictive analytics: demand/revenue forecasts, cancellation probability
// and churn risk. Every predicted number is labelled as predicted.
package analytics

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/booking"
	"github.com/Arman9444/ServiceSphere/internal/jobs"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/cache"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/provider"
)

const JobTrain = "analytics.train_models"

type Service struct {
	pool     *pgxpool.Pool
	log      *slog.Logger
	cache    cache.Cache
	bookings *booking.Service
	model    modelCache
}

func NewService(pool *pgxpool.Pool, log *slog.Logger, c cache.Cache, b *booking.Service) *Service {
	return &Service{pool: pool, log: log, cache: c, bookings: b}
}

// TrainJob retrains the cancellation model (daily, and at startup if missing).
func (s *Service) TrainJob(ctx context.Context, _ jobs.Job) error {
	info, err := TrainModel(ctx, s.pool)
	if err != nil {
		s.log.Warn("model training skipped", "err", err)
		return nil // not enough data is not a failure worth retrying
	}
	s.model.mu.Lock()
	s.model.model = nil
	s.model.mu.Unlock()
	s.log.Info("cancellation model trained", "version", info.Version, "auc", info.AUC, "baseline_auc", info.BaselineAUC, "samples", info.Samples)
	return nil
}

// ---------- customer ----------

type MonthAmount struct {
	Month string `json:"month"`
	Cents int64  `json:"cents"`
}

type NameCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type CustomerDashboard struct {
	Counts          map[string]int    `json:"counts"`
	Upcoming        []booking.Booking `json:"upcoming"`
	SpendCentsTotal int64             `json:"spend_cents_total"`
	SpendByMonth    []MonthAmount     `json:"spend_by_month"`
	TopCategories   []NameCount       `json:"top_categories"`
	PendingReviews  []booking.Booking `json:"pending_reviews"`
}

func (s *Service) CustomerDashboard(ctx context.Context, p auth.Principal) (*CustomerDashboard, error) {
	d := &CustomerDashboard{Counts: map[string]int{}}
	var upcoming, completed, cancelled, total int
	if err := s.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE status IN ('pending', 'accepted', 'confirmed', 'in_progress') AND ends_at > now()),
		count(*) FILTER (WHERE status = 'completed'),
		count(*) FILTER (WHERE status IN ('cancelled', 'expired', 'rejected')),
		count(*) FROM bookings WHERE customer_id = $1`, p.UserID).Scan(&upcoming, &completed, &cancelled, &total); err != nil {
		return nil, err
	}
	d.Counts = map[string]int{"upcoming": upcoming, "completed": completed, "cancelled": cancelled, "total": total}
	now := time.Now()
	up, _, err := s.bookings.List(ctx, p, booking.ListFilter{Status: "pending,accepted,confirmed,in_progress", From: &now, Page: httpx.Pagination{Page: 1, PageSize: 5}})
	if err != nil {
		return nil, err
	}
	d.Upcoming = up
	if err := s.pool.QueryRow(ctx, `SELECT coalesce(sum(p.amount_cents - p.refunded_cents), 0) FROM payments p
		WHERE p.customer_id = $1 AND p.status IN ('succeeded', 'partially_refunded', 'refunded')`, p.UserID).Scan(&d.SpendCentsTotal); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT to_char(m, 'YYYY-MM'), coalesce(sum(p.amount_cents - p.refunded_cents), 0)
		FROM generate_series(date_trunc('month', now()) - interval '11 months', date_trunc('month', now()), interval '1 month') m
		LEFT JOIN payments p ON p.customer_id = $1 AND p.status IN ('succeeded', 'partially_refunded', 'refunded')
		     AND date_trunc('month', p.paid_at) = m
		GROUP BY m ORDER BY m`, p.UserID)
	if err != nil {
		return nil, err
	}
	d.SpendByMonth, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (MonthAmount, error) {
		var m MonthAmount
		err := r.Scan(&m.Month, &m.Cents)
		return m, err
	})
	if err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `SELECT c.name, count(*) FROM bookings b JOIN services s ON s.id = b.service_id
		JOIN service_categories c ON c.id = s.category_id WHERE b.customer_id = $1 GROUP BY c.name ORDER BY count(*) DESC LIMIT 5`, p.UserID)
	if err != nil {
		return nil, err
	}
	d.TopCategories, err = collectNameCount(rows)
	if err != nil {
		return nil, err
	}
	since := now.Add(-30 * 24 * time.Hour)
	done, _, err := s.bookings.List(ctx, p, booking.ListFilter{Status: "completed", From: &since, Page: httpx.Pagination{Page: 1, PageSize: 20}})
	if err != nil {
		return nil, err
	}
	d.PendingReviews = []booking.Booking{}
	for _, b := range done {
		if !b.HasReview {
			d.PendingReviews = append(d.PendingReviews, b)
		}
	}
	return d, nil
}

func collectNameCount(rows pgx.Rows) ([]NameCount, error) {
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (NameCount, error) {
		var n NameCount
		err := r.Scan(&n.Name, &n.Count)
		return n, err
	})
	if out == nil {
		out = []NameCount{}
	}
	return out, err
}

// ---------- provider ----------

type DateAmount struct {
	Date  string `json:"date"`
	Cents int64  `json:"cents"`
}

type TopService struct {
	ServiceID    uuid.UUID `json:"service_id"`
	Title        string    `json:"title"`
	Bookings     int       `json:"bookings"`
	RevenueCents int64     `json:"revenue_cents"`
}

type PeakHour struct {
	Weekday int `json:"weekday"` // 0 = Sunday
	Hour    int `json:"hour"`
	Count   int `json:"count"`
}

type ProviderDashboard struct {
	KPIs          map[string]any    `json:"kpis"`
	RevenueSeries []DateAmount      `json:"revenue_series"`
	Upcoming      []booking.Booking `json:"upcoming"`
	Pending       []booking.Booking `json:"pending_requests"`
	TopServices   []TopService      `json:"top_services"`
	PeakHours     []PeakHour        `json:"peak_hours"`
}

func (s *Service) providerID(ctx context.Context, p auth.Principal) (uuid.UUID, error) {
	id, err := provider.IDForUser(ctx, s.pool, p.UserID)
	if err != nil {
		return uuid.Nil, apperr.NotFound("provider profile")
	}
	return id, nil
}

func (s *Service) ProviderDashboard(ctx context.Context, p auth.Principal) (*ProviderDashboard, error) {
	pid, err := s.providerID(ctx, p)
	if err != nil {
		return nil, err
	}
	d := &ProviderDashboard{}
	var rev30, revPrev int64
	var b30, pending, completed90, cancelled90, total90, customers, repeat int
	var rating float64
	err = s.pool.QueryRow(ctx, `SELECT
		coalesce(sum(price_cents - platform_fee_cents) FILTER (WHERE status = 'completed' AND completed_at > now() - interval '30 days'), 0),
		coalesce(sum(price_cents - platform_fee_cents) FILTER (WHERE status = 'completed' AND completed_at <= now() - interval '30 days' AND completed_at > now() - interval '60 days'), 0),
		count(*) FILTER (WHERE created_at > now() - interval '30 days'),
		count(*) FILTER (WHERE status = 'pending'),
		count(*) FILTER (WHERE status = 'completed' AND starts_at > now() - interval '90 days'),
		count(*) FILTER (WHERE status IN ('cancelled', 'expired') AND starts_at > now() - interval '90 days'),
		count(*) FILTER (WHERE status IN ('completed', 'cancelled', 'expired') AND starts_at > now() - interval '90 days'),
		(SELECT count(DISTINCT customer_id) FROM bookings WHERE provider_id = $1 AND status = 'completed'),
		(SELECT count(*) FROM (SELECT customer_id FROM bookings WHERE provider_id = $1 AND status = 'completed' GROUP BY customer_id HAVING count(*) > 1) x),
		(SELECT rating_avg::float8 FROM provider_profiles WHERE id = $1)
		FROM bookings WHERE provider_id = $1`, pid).
		Scan(&rev30, &revPrev, &b30, &pending, &completed90, &cancelled90, &total90, &customers, &repeat, &rating)
	if err != nil {
		return nil, err
	}
	d.KPIs = map[string]any{
		"revenue_cents_30d": rev30, "revenue_change_pct": pctChange(rev30, revPrev), "bookings_30d": b30, "pending_requests": pending,
		"completion_rate": ratio(completed90, total90), "cancellation_rate": ratio(cancelled90, total90), "rating_avg": rating,
		"repeat_customer_rate": ratio(repeat, customers),
	}
	rows, err := s.pool.Query(ctx, `SELECT to_char(d, 'YYYY-MM-DD'), coalesce(sum(b.price_cents - b.platform_fee_cents), 0)
		FROM generate_series((now() AT TIME ZONE 'Asia/Dhaka')::date - 29, (now() AT TIME ZONE 'Asia/Dhaka')::date, interval '1 day') d
		LEFT JOIN bookings b ON b.provider_id = $1 AND b.status = 'completed' AND (b.completed_at AT TIME ZONE 'Asia/Dhaka')::date = d::date
		GROUP BY d ORDER BY d`, pid)
	if err != nil {
		return nil, err
	}
	d.RevenueSeries, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (DateAmount, error) {
		var x DateAmount
		err := r.Scan(&x.Date, &x.Cents)
		return x, err
	})
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if d.Upcoming, _, err = s.bookings.List(ctx, p, booking.ListFilter{Status: "accepted,confirmed,in_progress", From: &now, Page: httpx.Pagination{Page: 1, PageSize: 6}}); err != nil {
		return nil, err
	}
	if d.Pending, _, err = s.bookings.List(ctx, p, booking.ListFilter{Status: "pending", From: &now, Page: httpx.Pagination{Page: 1, PageSize: 10}}); err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `SELECT s.id, s.title, count(b.id), coalesce(sum(b.price_cents - b.platform_fee_cents) FILTER (WHERE b.status = 'completed'), 0)
		FROM services s LEFT JOIN bookings b ON b.service_id = s.id AND b.created_at > now() - interval '90 days'
		WHERE s.provider_id = $1 AND s.deleted_at IS NULL GROUP BY s.id, s.title ORDER BY count(b.id) DESC LIMIT 5`, pid)
	if err != nil {
		return nil, err
	}
	d.TopServices, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (TopService, error) {
		var t TopService
		err := r.Scan(&t.ServiceID, &t.Title, &t.Bookings, &t.RevenueCents)
		return t, err
	})
	if err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `SELECT extract(dow FROM b.starts_at AT TIME ZONE pp.timezone)::int, extract(hour FROM b.starts_at AT TIME ZONE pp.timezone)::int, count(*)
		FROM bookings b JOIN provider_profiles pp ON pp.id = b.provider_id
		WHERE b.provider_id = $1 AND b.starts_at > now() - interval '90 days' AND b.status NOT IN ('rejected', 'expired')
		GROUP BY 1, 2 ORDER BY 1, 2`, pid)
	if err != nil {
		return nil, err
	}
	d.PeakHours, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (PeakHour, error) {
		var x PeakHour
		err := r.Scan(&x.Weekday, &x.Hour, &x.Count)
		return x, err
	})
	if d.TopServices == nil {
		d.TopServices = []TopService{}
	}
	if d.PeakHours == nil {
		d.PeakHours = []PeakHour{}
	}
	return d, err
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return round3(float64(a) / float64(b))
}

func pctChange(cur, prev int64) *float64 {
	if prev == 0 {
		return nil
	}
	v := round2(float64(cur-prev) / float64(prev) * 100)
	return &v
}

// WeekPoint is one week of actual history.
type WeekPoint struct {
	WeekStart    string `json:"week_start"`
	Bookings     int    `json:"bookings"`
	RevenueCents int64  `json:"revenue_cents"`
}

// ForecastPoint is one predicted week.
type ForecastPoint struct {
	WeekStart    string  `json:"week_start"`
	Bookings     float64 `json:"bookings"`
	Lower        float64 `json:"lower"`
	Upper        float64 `json:"upper"`
	RevenueCents int64   `json:"revenue_cents"`
}

type Forecast struct {
	Kind         string          `json:"kind"` // always "predicted"
	Method       string          `json:"method"`
	HorizonWeeks int             `json:"horizon_weeks"`
	Points       []ForecastPoint `json:"points"`
	Backtest     *Backtest       `json:"backtest"`
	Note         string          `json:"note,omitempty"`
}

// weekly returns complete weeks (Monday-based, Asia/Dhaka) of demand: bookings
// that were not rejected/expired by start week, plus completed revenue.
func (s *Service) weekly(ctx context.Context, providerID *uuid.UUID, categoryID *uuid.UUID, weeks int) ([]WeekPoint, error) {
	rows, err := s.pool.Query(ctx, `
		WITH w AS (
			SELECT generate_series(date_trunc('week', now() AT TIME ZONE 'Asia/Dhaka') - make_interval(weeks => $3),
			                       date_trunc('week', now() AT TIME ZONE 'Asia/Dhaka') - interval '1 week', interval '1 week') AS ws
		)
		SELECT to_char(w.ws, 'YYYY-MM-DD'),
		       count(b.id) FILTER (WHERE b.status NOT IN ('rejected', 'expired')),
		       coalesce(sum(b.price_cents) FILTER (WHERE b.status = 'completed'), 0)
		FROM w LEFT JOIN bookings b ON date_trunc('week', b.starts_at AT TIME ZONE 'Asia/Dhaka') = w.ws
		     AND ($1::uuid IS NULL OR b.provider_id = $1)
		     AND ($2::uuid IS NULL OR b.service_id IN (SELECT id FROM services WHERE category_id = $2))
		GROUP BY w.ws ORDER BY w.ws`, providerID, categoryID, weeks)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (WeekPoint, error) {
		var p WeekPoint
		err := r.Scan(&p.WeekStart, &p.Bookings, &p.RevenueCents)
		return p, err
	})
}

func buildForecast(hist []WeekPoint, horizon int) Forecast {
	f := Forecast{Kind: "predicted", Method: "holt_linear_damped (exponential smoothing)", HorizonWeeks: horizon, Points: []ForecastPoint{}}
	// Skip leading empty weeks (before the provider started).
	start := 0
	for start < len(hist) && hist[start].Bookings == 0 {
		start++
	}
	h := hist[start:]
	if len(h) < 4 {
		f.Note = "Not enough history for a forecast (need at least 4 active weeks)."
		return f
	}
	y := make([]float64, len(h))
	var revSum int64
	var bookSum int
	for i, p := range h {
		y[i] = float64(p.Bookings)
		if i >= len(h)-8 {
			revSum += p.RevenueCents
			bookSum += p.Bookings
		}
	}
	avgRev := 0.0
	if bookSum > 0 {
		avgRev = float64(revSum) / float64(bookSum)
	}
	last, _ := time.Parse("2006-01-02", h[len(h)-1].WeekStart)
	for i, p := range FitHolt(y).Forecast(horizon) {
		f.Points = append(f.Points, ForecastPoint{WeekStart: last.AddDate(0, 0, 7*(i+1)).Format("2006-01-02"),
			Bookings: round2(p.Value), Lower: round2(p.Lower), Upper: round2(p.Upper), RevenueCents: int64(math.Round(p.Value * avgRev))})
	}
	f.Backtest = RunBacktest(y, 4)
	return f
}

type Churn struct {
	CustomerName  string    `json:"customer_name"`
	LastBookingAt time.Time `json:"last_booking_at"`
	Bookings      int       `json:"bookings"`
	Probability   float64   `json:"probability"`
	Reason        string    `json:"reason"`
}

type ServicePerf struct {
	ServiceID        uuid.UUID `json:"service_id"`
	Title            string    `json:"title"`
	Bookings         int       `json:"bookings"`
	RevenueCents     int64     `json:"revenue_cents"`
	CancellationRate float64   `json:"cancellation_rate"`
	RatingAvg        float64   `json:"rating_avg"`
}

type ProviderAnalytics struct {
	History            []WeekPoint   `json:"history"`
	Forecast           Forecast      `json:"forecast"`
	CancellationRisk   []Risk        `json:"cancellation_risk"`
	ChurnRisk          []Churn       `json:"churn_risk"`
	ServicePerformance []ServicePerf `json:"service_performance"`
	Model              *ModelInfo    `json:"model"`
}

func (s *Service) ProviderAnalytics(ctx context.Context, p auth.Principal, weeks int) (*ProviderAnalytics, error) {
	pid, err := s.providerID(ctx, p)
	if err != nil {
		return nil, err
	}
	weeks = min(max(weeks, 8), 104)
	out := &ProviderAnalytics{}
	if out.History, err = s.weekly(ctx, &pid, nil, weeks); err != nil {
		return nil, err
	}
	out.Forecast = buildForecast(out.History, 8)
	if out.CancellationRisk, out.Model, err = s.UpcomingRisk(ctx, pid, 15); err != nil {
		return nil, err
	}
	if out.ChurnRisk, err = s.churn(ctx, pid); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT s.id, s.title, count(b.id) FILTER (WHERE b.status = 'completed'),
		coalesce(sum(b.price_cents - b.platform_fee_cents) FILTER (WHERE b.status = 'completed'), 0),
		coalesce(count(b.id) FILTER (WHERE b.status IN ('cancelled', 'expired'))::float8 / nullif(count(b.id) FILTER (WHERE b.status IN ('completed', 'cancelled', 'expired')), 0), 0),
		s.rating_avg::float8
		FROM services s LEFT JOIN bookings b ON b.service_id = s.id AND b.starts_at > now() - make_interval(weeks => $2)
		WHERE s.provider_id = $1 AND s.deleted_at IS NULL GROUP BY s.id ORDER BY 3 DESC`, pid, weeks)
	if err != nil {
		return nil, err
	}
	out.ServicePerformance, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (ServicePerf, error) {
		var x ServicePerf
		err := r.Scan(&x.ServiceID, &x.Title, &x.Bookings, &x.RevenueCents, &x.CancellationRate, &x.RatingAvg)
		x.CancellationRate = round3(x.CancellationRate)
		return x, err
	})
	if out.ServicePerformance == nil {
		out.ServicePerformance = []ServicePerf{}
	}
	return out, err
}

// churn estimates, for repeat customers, the chance they have stopped coming:
// with an exponential model of their inter-booking gaps (mean = their average
// gap), P(next booking would already have happened) = 1 − e^(−days_since / gap).
// Only customers past their usual gap are listed.
func (s *Service) churn(ctx context.Context, pid uuid.UUID) ([]Churn, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT u.full_name, max(b.starts_at), count(*),
		       CASE WHEN count(*) > 1 THEN extract(epoch FROM (max(b.starts_at) - min(b.starts_at))) / 86400 / (count(*) - 1) ELSE 45 END
		FROM bookings b JOIN users u ON u.id = b.customer_id
		WHERE b.provider_id = $1 AND b.status = 'completed'
		GROUP BY u.id, u.full_name HAVING max(b.starts_at) < now() - interval '14 days'`, pid)
	if err != nil {
		return nil, err
	}
	out := []Churn{}
	for rows.Next() {
		var c Churn
		var gap float64
		if err := rows.Scan(&c.CustomerName, &c.LastBookingAt, &c.Bookings, &gap); err != nil {
			rows.Close()
			return nil, err
		}
		gap = math.Max(gap, 7)
		since := time.Since(c.LastBookingAt).Hours() / 24
		if since < gap {
			continue
		}
		c.Probability = round2(1 - math.Exp(-since/gap))
		if c.Bookings > 1 {
			c.Reason = fmt.Sprintf("No booking for %.0f days; usually books every %.0f days", since, gap)
		} else {
			c.Reason = fmt.Sprintf("Single booking %.0f days ago and no return yet", since)
		}
		c.CustomerName = shortName(c.CustomerName)
		out = append(out, c)
	}
	rows.Close()
	sortChurn(out)
	if len(out) > 10 {
		out = out[:10]
	}
	return out, rows.Err()
}

func sortChurn(c []Churn) {
	for i := 1; i < len(c); i++ {
		for j := i; j > 0 && c[j].Probability > c[j-1].Probability; j-- {
			c[j], c[j-1] = c[j-1], c[j]
		}
	}
}

func shortName(full string) string {
	var first, initial string
	for i, part := range splitFields(full) {
		if i == 0 {
			first = part
		} else if i == 1 && part != "" {
			initial = string([]rune(part)[0]) + "."
		}
	}
	if initial == "" {
		return first
	}
	return first + " " + initial
}

func splitFields(s string) []string {
	var out []string
	cur := []rune{}
	for _, r := range s {
		if r == ' ' {
			if len(cur) > 0 {
				out = append(out, string(cur))
				cur = cur[:0]
			}
			continue
		}
		cur = append(cur, r)
	}
	if len(cur) > 0 {
		out = append(out, string(cur))
	}
	return out
}

// ---------- admin ----------

type StatusCount struct {
	Status string `json:"status"`
	Count  int    `json:"count"`
}

type CategoryStat struct {
	Name     string `json:"name"`
	Bookings int    `json:"bookings"`
	GMVCents int64  `json:"gmv_cents"`
}

type SignupPoint struct {
	Date      string `json:"date"`
	Customers int    `json:"customers"`
	Providers int    `json:"providers"`
}

type AdminDashboard struct {
	KPIs             map[string]any `json:"kpis"`
	GMVSeries        []DateAmount   `json:"gmv_series"`
	BookingsByStatus []StatusCount  `json:"bookings_by_status"`
	TopCategories    []CategoryStat `json:"top_categories"`
	SignupsSeries    []SignupPoint  `json:"signups_series"`
}

func (s *Service) AdminDashboard(ctx context.Context) (*AdminDashboard, error) {
	return cache.GetJSON(ctx, s.cache, "analytics:admin:v1", time.Minute, func(ctx context.Context) (*AdminDashboard, error) {
		d := &AdminDashboard{}
		var gmv, fees int64
		var b30, activeCustomers, activeProviders, verifications, disputes, tickets, flags, refunds int
		err := s.pool.QueryRow(ctx, `SELECT
			coalesce((SELECT sum(amount_cents) FROM payments WHERE paid_at > now() - interval '30 days' AND status IN ('succeeded', 'partially_refunded', 'refunded')), 0),
			coalesce((SELECT sum(platform_fee_cents) FROM bookings WHERE status = 'completed' AND completed_at > now() - interval '30 days'), 0),
			(SELECT count(*) FROM bookings WHERE created_at > now() - interval '30 days'),
			(SELECT count(DISTINCT customer_id) FROM bookings WHERE created_at > now() - interval '30 days'),
			(SELECT count(*) FROM provider_profiles WHERE verification_status = 'approved'),
			(SELECT count(*) FROM provider_verifications WHERE status = 'pending'),
			(SELECT count(*) FROM disputes WHERE status IN ('open', 'under_review')),
			(SELECT count(*) FROM support_tickets WHERE status IN ('open', 'pending')),
			(SELECT count(*) FROM fraud_flags WHERE status = 'open'),
			(SELECT count(*) FROM refunds WHERE status = 'requested')`).
			Scan(&gmv, &fees, &b30, &activeCustomers, &activeProviders, &verifications, &disputes, &tickets, &flags, &refunds)
		if err != nil {
			return nil, err
		}
		d.KPIs = map[string]any{"gmv_cents_30d": gmv, "platform_fee_cents_30d": fees, "bookings_30d": b30, "active_customers_30d": activeCustomers,
			"active_providers": activeProviders, "pending_verifications": verifications, "open_disputes": disputes, "open_tickets": tickets,
			"open_fraud_flags": flags, "pending_refunds": refunds}
		rows, err := s.pool.Query(ctx, `SELECT to_char(d, 'YYYY-MM-DD'), coalesce(sum(p.amount_cents), 0)
			FROM generate_series((now() AT TIME ZONE 'Asia/Dhaka')::date - 29, (now() AT TIME ZONE 'Asia/Dhaka')::date, interval '1 day') d
			LEFT JOIN payments p ON (p.paid_at AT TIME ZONE 'Asia/Dhaka')::date = d::date AND p.status IN ('succeeded', 'partially_refunded', 'refunded')
			GROUP BY d ORDER BY d`)
		if err != nil {
			return nil, err
		}
		if d.GMVSeries, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (DateAmount, error) {
			var x DateAmount
			err := r.Scan(&x.Date, &x.Cents)
			return x, err
		}); err != nil {
			return nil, err
		}
		rows, err = s.pool.Query(ctx, `SELECT status, count(*) FROM bookings WHERE created_at > now() - interval '30 days' GROUP BY status ORDER BY count(*) DESC`)
		if err != nil {
			return nil, err
		}
		if d.BookingsByStatus, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (StatusCount, error) {
			var x StatusCount
			err := r.Scan(&x.Status, &x.Count)
			return x, err
		}); err != nil {
			return nil, err
		}
		rows, err = s.pool.Query(ctx, `SELECT c.name, count(b.id), coalesce(sum(b.price_cents) FILTER (WHERE b.status = 'completed'), 0)
			FROM bookings b JOIN services s ON s.id = b.service_id JOIN service_categories c ON c.id = s.category_id
			WHERE b.created_at > now() - interval '30 days' GROUP BY c.name ORDER BY count(b.id) DESC LIMIT 8`)
		if err != nil {
			return nil, err
		}
		if d.TopCategories, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (CategoryStat, error) {
			var x CategoryStat
			err := r.Scan(&x.Name, &x.Bookings, &x.GMVCents)
			return x, err
		}); err != nil {
			return nil, err
		}
		rows, err = s.pool.Query(ctx, `SELECT to_char(d, 'YYYY-MM-DD'),
			count(u.id) FILTER (WHERE u.role = 'customer'), count(u.id) FILTER (WHERE u.role = 'provider')
			FROM generate_series((now() AT TIME ZONE 'Asia/Dhaka')::date - 29, (now() AT TIME ZONE 'Asia/Dhaka')::date, interval '1 day') d
			LEFT JOIN users u ON (u.created_at AT TIME ZONE 'Asia/Dhaka')::date = d::date GROUP BY d ORDER BY d`)
		if err != nil {
			return nil, err
		}
		d.SignupsSeries, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (SignupPoint, error) {
			var x SignupPoint
			err := r.Scan(&x.Date, &x.Customers, &x.Providers)
			return x, err
		})
		if d.BookingsByStatus == nil {
			d.BookingsByStatus = []StatusCount{}
		}
		if d.TopCategories == nil {
			d.TopCategories = []CategoryStat{}
		}
		return d, err
	})
}

type CategoryForecast struct {
	Category         string  `json:"category"`
	NextWeekBookings float64 `json:"next_week_bookings"`
	Lower            float64 `json:"lower"`
	Upper            float64 `json:"upper"`
}

type PlatformForecast struct {
	History    []WeekPoint        `json:"history"`
	Forecast   Forecast           `json:"forecast"`
	ByCategory []CategoryForecast `json:"by_category"`
}

func (s *Service) AdminForecast(ctx context.Context, horizon int) (*PlatformForecast, error) {
	horizon = min(max(horizon, 1), 12)
	key := fmt.Sprintf("analytics:forecast:%d", horizon)
	return cache.GetJSON(ctx, s.cache, key, 10*time.Minute, func(ctx context.Context) (*PlatformForecast, error) {
		hist, err := s.weekly(ctx, nil, nil, 26)
		if err != nil {
			return nil, err
		}
		out := &PlatformForecast{History: hist, Forecast: buildForecast(hist, horizon), ByCategory: []CategoryForecast{}}
		rows, err := s.pool.Query(ctx, `SELECT id, name FROM service_categories WHERE is_active ORDER BY sort_order`)
		if err != nil {
			return nil, err
		}
		type cat struct {
			id   uuid.UUID
			name string
		}
		cats, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (cat, error) {
			var c cat
			err := r.Scan(&c.id, &c.name)
			return c, err
		})
		if err != nil {
			return nil, err
		}
		for _, c := range cats {
			h, err := s.weekly(ctx, nil, &c.id, 26)
			if err != nil {
				return nil, err
			}
			f := buildForecast(h, 1)
			if len(f.Points) == 1 {
				out.ByCategory = append(out.ByCategory, CategoryForecast{Category: c.name, NextWeekBookings: f.Points[0].Bookings,
					Lower: f.Points[0].Lower, Upper: f.Points[0].Upper})
			}
		}
		return out, nil
	})
}
