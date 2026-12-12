// Package fraud detects suspicious activity with explainable rules
// (AI feature 12). Every flag carries a plain-language explanation and the
// evidence behind it, and waits for a human administrator. The package never
// suspends accounts, hides content or blocks payments on its own.
package fraud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/audit"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/jobs"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
)

// JobScan is the job kind for a full scan (periodic and on demand).
const JobScan = "fraud.scan"

type Service struct {
	pool *pgxpool.Pool
	log  *slog.Logger
}

func NewService(pool *pgxpool.Pool, log *slog.Logger) *Service { return &Service{pool: pool, log: log} }

// Finding is one rule hit before it is stored as a flag.
type Finding struct {
	SubjectType string
	SubjectID   uuid.UUID
	Rule        string
	Severity    string
	Score       float64
	Explanation string
	Evidence    []string
}

// Rule describes a detector (also listed in the admin UI and docs).
type Rule struct {
	Name        string `json:"name"`
	Subject     string `json:"subject"`
	Description string `json:"description"`
	detect      func(ctx context.Context, db *pgxpool.Pool) ([]Finding, error)
}

// Rules is the detector catalogue. Thresholds are deliberately conservative:
// a false flag costs an administrator a minute; it never harms the user.
var Rules = []Rule{
	{"review_burst", "provider", "5+ reviews for one provider within 24 hours, mostly from accounts younger than 14 days.", reviewBurst},
	{"shared_ip_reviews", "provider", "3+ different customers who signed in from the same IP address reviewed the same provider within 30 days.", sharedIPReviews},
	{"customer_cancellation_abuse", "user", "A customer cancelled 4+ bookings in 30 days, at least 60% of everything they booked.", customerCancellations},
	{"provider_cancellations", "provider", "A provider cancelled 3+ paid bookings in 30 days.", providerCancellations},
	{"payment_failure_burst", "user", "5+ failed payment attempts by one customer within 24 hours.", paymentFailures},
	{"refund_rate_outlier", "provider", "A provider's 90-day refund rate is more than 2.5 standard deviations above the platform average (min. 5 paid bookings).", refundOutliers},
	{"rating_sentiment_mismatch", "review", "The star rating contradicts the written text (e.g. 5 stars with clearly negative text).", ratingMismatch},
	{"booking_velocity", "user", "A customer created 6+ bookings within one hour.", bookingVelocity},
}

// ScanResult summarises one scan.
type ScanResult struct {
	Findings int            `json:"findings"`
	Created  int            `json:"created"`
	Updated  int            `json:"updated"`
	Skipped  int            `json:"skipped"` // recently dismissed
	ByRule   map[string]int `json:"by_rule"`
	Errors   []string       `json:"errors"`
	Duration string         `json:"duration"`
}

// Scan runs every rule and upserts open flags.
func (s *Service) Scan(ctx context.Context) (*ScanResult, error) {
	start := time.Now()
	res := &ScanResult{ByRule: map[string]int{}, Errors: []string{}}
	for _, r := range Rules {
		fs, err := r.detect(ctx, s.pool)
		if err != nil {
			s.log.ErrorContext(ctx, "fraud rule failed", "rule", r.Name, "err", err)
			res.Errors = append(res.Errors, r.Name)
			continue
		}
		res.ByRule[r.Name] = len(fs)
		for _, f := range fs {
			res.Findings++
			created, skipped, err := s.upsert(ctx, f)
			if err != nil {
				return nil, err
			}
			switch {
			case skipped:
				res.Skipped++
			case created:
				res.Created++
			default:
				res.Updated++
			}
		}
	}
	res.Duration = time.Since(start).Round(time.Millisecond).String()
	return res, nil
}

func (s *Service) upsert(ctx context.Context, f Finding) (created, skipped bool, err error) {
	// Respect a human decision: a subject dismissed for this rule in the last
	// 14 days is not re-flagged unless the evidence got stronger (higher score).
	// score is a float4 column and scores are rounded to 2 decimals, so round
	// again here: 0.7 stored as real reads back as 0.699999988 and would
	// otherwise look "stronger" on every scan.
	var dismissedScore *float64
	err = s.pool.QueryRow(ctx, `SELECT round(max(score)::numeric, 2)::float8 FROM fraud_flags WHERE subject_type = $1 AND subject_id = $2 AND rule = $3
		AND status = 'dismissed' AND reviewed_at > now() - interval '14 days'`, f.SubjectType, f.SubjectID, f.Rule).Scan(&dismissedScore)
	if err != nil {
		return false, false, err
	}
	if dismissedScore != nil && f.Score <= *dismissedScore {
		return false, true, nil
	}
	details, _ := json.Marshal(map[string]any{"explanation": f.Explanation, "evidence": f.Evidence})
	err = s.pool.QueryRow(ctx, `
		INSERT INTO fraud_flags (subject_type, subject_id, rule, severity, score, details)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (subject_type, subject_id, rule) WHERE status = 'open'
		DO UPDATE SET severity = EXCLUDED.severity, score = EXCLUDED.score, details = EXCLUDED.details
		RETURNING (xmax = 0)`, f.SubjectType, f.SubjectID, f.Rule, f.Severity, f.Score, details).Scan(&created)
	return created, false, err
}

// ScanJob is the jobs.Handler for JobScan.
func (s *Service) ScanJob(ctx context.Context, _ jobs.Job) error {
	res, err := s.Scan(ctx)
	if err != nil {
		return err
	}
	s.log.InfoContext(ctx, "fraud scan complete", "findings", res.Findings, "created", res.Created, "updated", res.Updated, "skipped", res.Skipped)
	return nil
}

// RequestScan enqueues a scan and returns the job id.
func (s *Service) RequestScan(ctx context.Context, admin auth.Principal) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO jobs (kind, payload, max_attempts) VALUES ($1, '{}', 3) RETURNING id`, JobScan).Scan(&id)
	if err != nil {
		return 0, err
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{ActorID: admin.UserID, ActorRole: string(admin.Role), Action: "fraud.scan_requested",
		EntityType: "job", EntityID: fmt.Sprint(id)})
	return id, nil
}

// ---------- flags (admin) ----------

type Flag struct {
	ID           uuid.UUID      `json:"id"`
	SubjectType  string         `json:"subject_type"`
	SubjectID    uuid.UUID      `json:"subject_id"`
	SubjectLabel string         `json:"subject_label"`
	Rule         string         `json:"rule"`
	Severity     string         `json:"severity"`
	Score        float64        `json:"score"`
	Details      map[string]any `json:"details"`
	Status       string         `json:"status"`
	ReviewNote   *string        `json:"review_note"`
	ReviewedAt   *time.Time     `json:"reviewed_at"`
	CreatedAt    time.Time      `json:"created_at"`
}

const flagSelect = `
	SELECT f.id, f.subject_type, f.subject_id,
	       coalesce(CASE f.subject_type
	           WHEN 'user' THEN (SELECT u.full_name || ' (' || u.role || ')' FROM users u WHERE u.id = f.subject_id)
	           WHEN 'provider' THEN (SELECT p.business_name FROM provider_profiles p WHERE p.id = f.subject_id)
	           WHEN 'review' THEN (SELECT r.rating || '★ review: ' || left(r.comment, 60) FROM reviews r WHERE r.id = f.subject_id)
	           WHEN 'payment' THEN (SELECT 'Payment for ' || b.reference FROM payments pm JOIN bookings b ON b.id = pm.booking_id WHERE pm.id = f.subject_id)
	       END, '(deleted)'),
	       f.rule, f.severity, f.score::float8, f.details, f.status, f.review_note, f.reviewed_at, f.created_at
	FROM fraud_flags f `

func scanFlag(r pgx.CollectableRow) (Flag, error) {
	var f Flag
	var raw []byte
	err := r.Scan(&f.ID, &f.SubjectType, &f.SubjectID, &f.SubjectLabel, &f.Rule, &f.Severity, &f.Score, &raw, &f.Status, &f.ReviewNote, &f.ReviewedAt, &f.CreatedAt)
	_ = json.Unmarshal(raw, &f.Details)
	return f, err
}

func (s *Service) List(ctx context.Context, status, severity string, pg httpx.Pagination) ([]Flag, int64, error) {
	where := `WHERE ($1 = '' OR f.status = $1) AND ($2 = '' OR f.severity = $2)`
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM fraud_flags f `+where, status, severity).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, flagSelect+where+`
		ORDER BY (f.status = 'open') DESC, CASE f.severity WHEN 'high' THEN 0 WHEN 'medium' THEN 1 ELSE 2 END, f.created_at DESC
		LIMIT $3 OFFSET $4`, status, severity, pg.Limit(), pg.Offset())
	if err != nil {
		return nil, 0, err
	}
	out, err := pgx.CollectRows(rows, scanFlag)
	return out, total, err
}

// Review records the administrator's decision. Confirming a flag does NOT
// suspend anyone: account actions are separate, manual and audited.
func (s *Service) Review(ctx context.Context, admin auth.Principal, id uuid.UUID, status, note string) (*Flag, error) {
	note = strings.TrimSpace(note)
	v := validate.New()
	v.OneOf("status", status, "dismissed", "confirmed")
	v.Len("note", note, 3, 1000)
	if err := v.Err(); err != nil {
		return nil, err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE fraud_flags SET status = $2, review_note = $3, reviewed_by = $4, reviewed_at = now()
		WHERE id = $1 AND status = 'open'`, id, status, note, admin.UserID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		_ = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM fraud_flags WHERE id = $1)`, id).Scan(&exists)
		if !exists {
			return nil, apperr.NotFound("flag")
		}
		return nil, apperr.Conflict("flag_already_reviewed", "This flag has already been reviewed.")
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{ActorID: admin.UserID, ActorRole: string(admin.Role), Action: "fraud.flag_" + status,
		EntityType: "fraud_flag", EntityID: id.String(), Metadata: map[string]any{"note": note}})
	rows, err := s.pool.Query(ctx, flagSelect+`WHERE f.id = $1`, id)
	if err != nil {
		return nil, err
	}
	f, err := pgx.CollectExactlyOneRow(rows, scanFlag)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("flag")
	}
	return &f, err
}

// OpenCount is used by dashboards.
func (s *Service) OpenCount(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM fraud_flags WHERE status = 'open'`).Scan(&n)
	return n, err
}

// ---------- rules ----------

func severityFor(score, medium, high float64) string {
	switch {
	case score >= high:
		return "high"
	case score >= medium:
		return "medium"
	default:
		return "low"
	}
}

func reviewBurst(ctx context.Context, db *pgxpool.Pool) ([]Finding, error) {
	rows, err := db.Query(ctx, `
		WITH w AS (
			SELECT r.provider_id, r.id, r.rating, r.created_at, u.created_at AS account_created,
			       count(*) OVER (PARTITION BY r.provider_id ORDER BY r.created_at RANGE BETWEEN interval '24 hours' PRECEDING AND CURRENT ROW) AS n24
			FROM reviews r JOIN users u ON u.id = r.customer_id
			WHERE r.created_at > now() - interval '30 days')
		SELECT provider_id, max(n24),
		       count(*) FILTER (WHERE created_at - account_created < interval '14 days'),
		       count(*), avg(rating)::float8, min(created_at), max(created_at)
		FROM w GROUP BY provider_id HAVING max(n24) >= 5`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Finding
	for rows.Next() {
		var (
			pid                uuid.UUID
			peak, young, total int
			avg                float64
			firstAt, lastAt    time.Time
		)
		if err := rows.Scan(&pid, &peak, &young, &total, &avg, &firstAt, &lastAt); err != nil {
			return nil, err
		}
		share := float64(young) / float64(total)
		if share < 0.6 {
			continue
		}
		score := math.Min(1, float64(peak)/10*0.6+share*0.4)
		out = append(out, Finding{SubjectType: "provider", SubjectID: pid, Rule: "review_burst", Severity: severityFor(score, 0.5, 0.8), Score: round2(score),
			Explanation: fmt.Sprintf("%d reviews arrived within 24 hours, and %.0f%% of this provider's recent reviewers had accounts less than 14 days old.", peak, share*100),
			Evidence: []string{fmt.Sprintf("Reviews in the last 30 days: %d (average %.1f★)", total, avg),
				fmt.Sprintf("From accounts younger than 14 days: %d", young),
				fmt.Sprintf("Window: %s – %s", firstAt.Format(time.DateOnly), lastAt.Format(time.DateOnly))}})
	}
	return out, rows.Err()
}

func maskIP(ip string) string {
	if i := strings.LastIndex(ip, "."); i > 0 && !strings.Contains(ip, ":") {
		return ip[:i] + ".x"
	}
	if i := strings.LastIndex(ip, ":"); i > 0 {
		return ip[:i] + ":x"
	}
	return "x"
}

func sharedIPReviews(ctx context.Context, db *pgxpool.Pool) ([]Finding, error) {
	rows, err := db.Query(ctx, `
		SELECT r.provider_id, s.ip, count(DISTINCT r.customer_id), count(DISTINCT r.id), avg(r.rating)::float8
		FROM reviews r
		JOIN auth_sessions s ON s.user_id = r.customer_id AND s.ip <> '' AND s.created_at > now() - interval '60 days'
		WHERE r.created_at > now() - interval '30 days'
		GROUP BY r.provider_id, s.ip
		HAVING count(DISTINCT r.customer_id) >= 3`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	best := map[uuid.UUID]Finding{}
	for rows.Next() {
		var (
			pid            uuid.UUID
			ip             string
			users, reviews int
			avg            float64
		)
		if err := rows.Scan(&pid, &ip, &users, &reviews, &avg); err != nil {
			return nil, err
		}
		score := math.Min(1, 0.3+float64(users)*0.15)
		f := Finding{SubjectType: "provider", SubjectID: pid, Rule: "shared_ip_reviews", Severity: severityFor(score, 0.6, 0.85), Score: round2(score),
			Explanation: fmt.Sprintf("%d different customers who reviewed this provider signed in from the same network address. This can be a shared office or family Wi-Fi — or a review ring.", users),
			Evidence:    []string{fmt.Sprintf("Shared address: %s (masked)", maskIP(ip)), fmt.Sprintf("Reviews from these accounts: %d, average %.1f★", reviews, avg)}}
		if cur, ok := best[pid]; !ok || f.Score > cur.Score {
			best[pid] = f
		}
	}
	out := make([]Finding, 0, len(best))
	for _, f := range best {
		out = append(out, f)
	}
	return out, rows.Err()
}

func customerCancellations(ctx context.Context, db *pgxpool.Pool) ([]Finding, error) {
	rows, err := db.Query(ctx, `
		SELECT b.customer_id, count(*) FILTER (WHERE h.to_status = 'cancelled'), count(DISTINCT b.id)
		FROM bookings b
		LEFT JOIN booking_status_history h ON h.booking_id = b.id AND h.to_status = 'cancelled' AND h.actor_role = 'customer'
		WHERE b.created_at > now() - interval '30 days'
		GROUP BY b.customer_id
		HAVING count(*) FILTER (WHERE h.to_status = 'cancelled') >= 4`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Finding
	for rows.Next() {
		var (
			uid               uuid.UUID
			cancelled, booked int
		)
		if err := rows.Scan(&uid, &cancelled, &booked); err != nil {
			return nil, err
		}
		share := float64(cancelled) / float64(max(booked, 1))
		if share < 0.6 {
			continue
		}
		score := math.Min(1, share*0.6+float64(cancelled)/10*0.4)
		out = append(out, Finding{SubjectType: "user", SubjectID: uid, Rule: "customer_cancellation_abuse", Severity: severityFor(score, 0.6, 0.85), Score: round2(score),
			Explanation: fmt.Sprintf("This customer cancelled %d of %d bookings made in the last 30 days. Repeated late cancellations block providers' time.", cancelled, booked),
			Evidence:    []string{fmt.Sprintf("Cancelled by the customer: %d", cancelled), fmt.Sprintf("Bookings created: %d", booked)}})
	}
	return out, rows.Err()
}

func providerCancellations(ctx context.Context, db *pgxpool.Pool) ([]Finding, error) {
	rows, err := db.Query(ctx, `
		SELECT b.provider_id, count(*), array_agg(b.reference ORDER BY h.created_at DESC)
		FROM booking_status_history h JOIN bookings b ON b.id = h.booking_id
		WHERE h.to_status = 'cancelled' AND h.from_status = 'confirmed' AND h.actor_role = 'provider' AND h.created_at > now() - interval '30 days'
		GROUP BY b.provider_id HAVING count(*) >= 3`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Finding
	for rows.Next() {
		var (
			pid  uuid.UUID
			n    int
			refs []string
		)
		if err := rows.Scan(&pid, &n, &refs); err != nil {
			return nil, err
		}
		if len(refs) > 5 {
			refs = refs[:5]
		}
		score := math.Min(1, float64(n)/6)
		out = append(out, Finding{SubjectType: "provider", SubjectID: pid, Rule: "provider_cancellations", Severity: severityFor(score, 0.6, 0.9), Score: round2(score),
			Explanation: fmt.Sprintf("The provider cancelled %d paid bookings in the last 30 days (customers were refunded in full).", n),
			Evidence:    []string{"Bookings: " + strings.Join(refs, ", ")}})
	}
	return out, rows.Err()
}

func paymentFailures(ctx context.Context, db *pgxpool.Pool) ([]Finding, error) {
	rows, err := db.Query(ctx, `
		SELECT customer_id, count(*), count(DISTINCT booking_id), max(created_at)
		FROM payments WHERE status = 'failed' AND created_at > now() - interval '24 hours'
		GROUP BY customer_id HAVING count(*) >= 5`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Finding
	for rows.Next() {
		var (
			uid      uuid.UUID
			n, books int
			last     time.Time
		)
		if err := rows.Scan(&uid, &n, &books, &last); err != nil {
			return nil, err
		}
		score := math.Min(1, float64(n)/10)
		out = append(out, Finding{SubjectType: "user", SubjectID: uid, Rule: "payment_failure_burst", Severity: severityFor(score, 0.5, 0.9), Score: round2(score),
			Explanation: fmt.Sprintf("%d failed payment attempts in 24 hours. This can mean card testing with stolen cards — or simply a customer struggling with their bank.", n),
			Evidence:    []string{fmt.Sprintf("Bookings involved: %d", books), "Last failure: " + last.UTC().Format(time.RFC3339)}})
	}
	return out, rows.Err()
}

func refundOutliers(ctx context.Context, db *pgxpool.Pool) ([]Finding, error) {
	rows, err := db.Query(ctx, `
		SELECT b.provider_id, count(DISTINCT pm.id), count(DISTINCT pm.id) FILTER (WHERE pm.refunded_cents > 0),
		       coalesce(sum(pm.refunded_cents), 0)
		FROM payments pm JOIN bookings b ON b.id = pm.booking_id
		WHERE pm.status IN ('succeeded', 'refunded', 'partially_refunded') AND pm.created_at > now() - interval '90 days'
		GROUP BY b.provider_id`)
	if err != nil {
		return nil, err
	}
	type stat struct {
		id             uuid.UUID
		paid, refunded int
		cents          int64
		rate           float64
	}
	var all []stat
	for rows.Next() {
		var st stat
		if err := rows.Scan(&st.id, &st.paid, &st.refunded, &st.cents); err != nil {
			rows.Close()
			return nil, err
		}
		st.rate = float64(st.refunded) / float64(max(st.paid, 1))
		all = append(all, st)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(all) < 4 {
		return nil, nil // not enough providers for a meaningful average
	}
	var mean, sd float64
	for _, st := range all {
		mean += st.rate
	}
	mean /= float64(len(all))
	for _, st := range all {
		sd += (st.rate - mean) * (st.rate - mean)
	}
	sd = math.Sqrt(sd / float64(len(all)))
	if sd < 0.01 {
		return nil, nil
	}
	var out []Finding
	for _, st := range all {
		z := (st.rate - mean) / sd
		if st.paid < 5 || z < 2.5 {
			continue
		}
		score := math.Min(1, z/5)
		out = append(out, Finding{SubjectType: "provider", SubjectID: st.id, Rule: "refund_rate_outlier", Severity: severityFor(score, 0.6, 0.8), Score: round2(score),
			Explanation: fmt.Sprintf("%.0f%% of this provider's paid bookings were refunded in 90 days, versus a platform average of %.0f%% (z = %.1f).", st.rate*100, mean*100, z),
			Evidence: []string{fmt.Sprintf("Paid bookings: %d, refunded: %d", st.paid, st.refunded),
				fmt.Sprintf("Refunded amount: ৳%d", st.cents/100)}})
	}
	return out, nil
}

func ratingMismatch(ctx context.Context, db *pgxpool.Pool) ([]Finding, error) {
	rows, err := db.Query(ctx, `
		SELECT r.id, r.rating, a.score::float8, a.sentiment, left(r.comment, 160)
		FROM reviews r JOIN review_analyses a ON a.review_id = r.id
		WHERE r.created_at > now() - interval '90 days' AND length(r.comment) >= 20
		  AND ((r.rating >= 5 AND a.sentiment = 'negative' AND a.score <= -0.4) OR (r.rating <= 1 AND a.sentiment = 'positive' AND a.score >= 0.5))`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Finding
	for rows.Next() {
		var (
			id         uuid.UUID
			rating     int
			score      float64
			sent, text string
		)
		if err := rows.Scan(&id, &rating, &score, &sent, &text); err != nil {
			return nil, err
		}
		out = append(out, Finding{SubjectType: "review", SubjectID: id, Rule: "rating_sentiment_mismatch", Severity: "low", Score: round2(math.Abs(score) * 0.6),
			Explanation: fmt.Sprintf("A %d★ rating with %s text (sentiment %.2f). Often an honest mistake (wrong star tapped); occasionally a manipulated rating.", rating, sent, score),
			Evidence:    []string{"Text: “" + text + "”"}})
	}
	return out, rows.Err()
}

func bookingVelocity(ctx context.Context, db *pgxpool.Pool) ([]Finding, error) {
	rows, err := db.Query(ctx, `
		SELECT customer_id, max(n), max(at) FROM (
			SELECT customer_id, created_at AS at,
			       count(*) OVER (PARTITION BY customer_id ORDER BY created_at RANGE BETWEEN interval '1 hour' PRECEDING AND CURRENT ROW) AS n
			FROM bookings WHERE created_at > now() - interval '7 days') x
		GROUP BY customer_id HAVING max(n) >= 6`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Finding
	for rows.Next() {
		var (
			uid uuid.UUID
			n   int
			at  time.Time
		)
		if err := rows.Scan(&uid, &n, &at); err != nil {
			return nil, err
		}
		score := math.Min(1, float64(n)/12)
		out = append(out, Finding{SubjectType: "user", SubjectID: uid, Rule: "booking_velocity", Severity: severityFor(score, 0.6, 0.9), Score: round2(score),
			Explanation: fmt.Sprintf("%d bookings created within one hour. Bots and slot-hoarding look like this; so does an office manager booking for a team.", n),
			Evidence:    []string{"Latest: " + at.UTC().Format(time.RFC3339)}})
	}
	return out, rows.Err()
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }
