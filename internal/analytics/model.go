package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The cancellation-probability model (AI feature 8, "cancellation probability").
// Features describe a booking using only what was known when it was made.

const ModelName = "cancellation_logreg"

var featureNames = []string{"lead_time_log_hours", "weekend", "evening_slot", "price_log", "customer_prior_bookings_log",
	"customer_prior_cancel_rate", "provider_rating", "via_assistant"}

type bookingRow struct {
	id          uuid.UUID
	reference   string
	status      string
	startsAt    time.Time
	createdAt   time.Time
	x           []float64
	priorN      int
	priorCancel int
	leadHours   float64
}

// featureSQL computes features for every booking; the window counts only the
// customer's earlier bookings, so no information from the future leaks in.
// Expired requests (the provider never answered) are not counted as the
// customer's cancellations.
const featureSQL = `
	SELECT * FROM (
		SELECT b.id, b.reference, b.status, b.starts_at, b.created_at, b.provider_id,
		       greatest(extract(epoch FROM (b.starts_at - b.created_at)) / 3600, 0)::float8 AS lead_h,
		       extract(isodow FROM b.starts_at AT TIME ZONE pp.timezone)::int AS dow,
		       extract(hour FROM b.starts_at AT TIME ZONE pp.timezone)::int AS hr,
		       b.price_cents, b.source, pp.rating_avg::float8 AS prating,
		       count(*) OVER w AS prior_n,
		       coalesce(sum(CASE WHEN b.status = 'cancelled' THEN 1 ELSE 0 END) OVER w, 0) AS prior_cancel
		FROM bookings b JOIN provider_profiles pp ON pp.id = b.provider_id
		WINDOW w AS (PARTITION BY b.customer_id ORDER BY b.created_at ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING)
	) f `

func scanFeatures(rows pgx.Rows) ([]bookingRow, error) {
	defer rows.Close()
	var out []bookingRow
	for rows.Next() {
		var r bookingRow
		var providerID uuid.UUID
		var leadH, prating float64
		var dow, hr int
		var price int64
		var source string
		var priorN, priorCancel int64
		if err := rows.Scan(&r.id, &r.reference, &r.status, &r.startsAt, &r.createdAt, &providerID, &leadH, &dow, &hr, &price, &source, &prating,
			&priorN, &priorCancel); err != nil {
			return nil, err
		}
		weekend := 0.0
		if dow == 5 || dow == 6 { // Friday and Saturday are the weekend in Bangladesh
			weekend = 1
		}
		evening := 0.0
		if hr >= 17 {
			evening = 1
		}
		assistant := 0.0
		if source == "assistant" {
			assistant = 1
		}
		if prating == 0 {
			prating = 4 // unrated provider: assume platform average
		}
		rate := (float64(priorCancel) + 1) / (float64(priorN) + 4) // smoothed toward 25%
		r.priorN, r.priorCancel, r.leadHours = int(priorN), int(priorCancel), leadH
		r.x = []float64{math.Log1p(leadH), weekend, evening, math.Log(float64(max(price, 100)) / 100), math.Log1p(float64(priorN)), rate, prating, assistant}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ModelInfo is shown on the analytics page ("model card").
type ModelInfo struct {
	Name         string    `json:"name"`
	Method       string    `json:"method"`
	Version      int       `json:"version"`
	AUC          float64   `json:"auc"`
	BaselineAUC  float64   `json:"baseline_auc"`
	Samples      int       `json:"samples"`
	PositiveRate float64   `json:"positive_rate"`
	TrainedAt    time.Time `json:"trained_at"`
	Features     []string  `json:"features"`
}

type modelCache struct {
	mu     sync.Mutex
	model  *LogReg
	info   *ModelInfo
	loaded time.Time
}

// TrainModel fits the model on finished bookings and stores a new version.
// A time-ordered 80/20 split gives an honest holdout AUC; the stored model is
// then refit on all data.
func TrainModel(ctx context.Context, pool *pgxpool.Pool) (*ModelInfo, error) {
	// Label: cancelled (1) vs completed (0). Expired and rejected requests never
	// became firm bookings, so they are not cancellations and are left out.
	rows, err := pool.Query(ctx, featureSQL+` WHERE status IN ('completed', 'cancelled') ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	data, err := scanFeatures(rows)
	if err != nil {
		return nil, err
	}
	var x [][]float64
	var y []float64
	positives := 0
	for _, r := range data {
		x = append(x, r.x)
		label := 0.0
		if r.status != "completed" {
			label, positives = 1, positives+1
		}
		y = append(y, label)
	}
	if len(x) < 60 || positives < 10 || len(x)-positives < 10 {
		return nil, fmt.Errorf("not enough labelled bookings to train (have %d, %d cancelled)", len(x), positives)
	}
	split := len(x) * 8 / 10
	holdout := Train(featureNames, x[:split], y[:split], 600, 0.3, 0.01)
	var scores, base []float64
	for i := split; i < len(x); i++ {
		scores = append(scores, holdout.Predict(x[i]))
		base = append(base, x[i][5]) // customer's prior cancel rate alone
	}
	info := &ModelInfo{Name: ModelName, Method: "logistic_regression (L2, standardised features)", AUC: round3(AUC(scores, y[split:])),
		BaselineAUC: round3(AUC(base, y[split:])), Samples: len(x), PositiveRate: round3(float64(positives) / float64(len(x))),
		Features: featureNames, TrainedAt: time.Now().UTC()}
	full := Train(featureNames, x, y, 600, 0.3, 0.01)
	params, _ := json.Marshal(full)
	metrics, _ := json.Marshal(map[string]any{"auc": info.AUC, "baseline_auc": info.BaselineAUC, "positive_rate": info.PositiveRate, "holdout": len(x) - split})
	err = pool.QueryRow(ctx, `INSERT INTO ml_models (name, version, params, metrics, sample_count)
		VALUES ($1, coalesce((SELECT max(version) FROM ml_models WHERE name = $1), 0) + 1, $2, $3, $4) RETURNING version`,
		ModelName, params, metrics, len(x)).Scan(&info.Version)
	return info, err
}

func (s *Service) loadModel(ctx context.Context) (*LogReg, *ModelInfo) {
	c := &s.model
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.info != nil && time.Since(c.loaded) < 10*time.Minute {
		return c.model, c.info
	}
	var params, metrics []byte
	info := &ModelInfo{Name: ModelName, Method: "logistic_regression (L2, standardised features)", Features: featureNames}
	err := s.pool.QueryRow(ctx, `SELECT version, params, metrics, sample_count, trained_at FROM ml_models WHERE name = $1 ORDER BY version DESC LIMIT 1`,
		ModelName).Scan(&info.Version, &params, &metrics, &info.Samples, &info.TrainedAt)
	if err != nil {
		return nil, nil
	}
	var m LogReg
	var mt struct {
		AUC          float64 `json:"auc"`
		BaselineAUC  float64 `json:"baseline_auc"`
		PositiveRate float64 `json:"positive_rate"`
	}
	if json.Unmarshal(params, &m) != nil || len(m.Weights) != len(featureNames) {
		return nil, nil
	}
	_ = json.Unmarshal(metrics, &mt)
	info.AUC, info.BaselineAUC, info.PositiveRate = mt.AUC, mt.BaselineAUC, mt.PositiveRate
	if info.AUC <= info.BaselineAUC {
		// The model did not beat the one-feature baseline on held-out data, so
		// it is not used; the transparent heuristic scores bookings instead.
		info.Method = fmt.Sprintf("heuristic (trained model v%d did not beat the baseline: AUC %.3f vs %.3f)", info.Version, info.AUC, info.BaselineAUC)
		c.model, c.info, c.loaded = nil, info, time.Now()
		return nil, info
	}
	c.model, c.info, c.loaded = &m, info, time.Now()
	return c.model, c.info
}

// Risk is one upcoming booking's cancellation probability with reasons.
type Risk struct {
	BookingID   uuid.UUID `json:"booking_id"`
	Reference   string    `json:"reference"`
	StartsAt    time.Time `json:"starts_at"`
	Status      string    `json:"status"`
	Probability float64   `json:"probability"`
	Factors     []string  `json:"factors"`
}

func factorText(c Contribution, r bookingRow) string {
	switch c.Feature {
	case "lead_time_log_hours":
		if r.leadHours < 24 {
			return "Booked less than 24 hours ahead"
		}
		return "Short lead time compared with typical bookings"
	case "customer_prior_cancel_rate":
		if r.priorN == 0 {
			return "First booking by this customer"
		}
		return fmt.Sprintf("Customer cancelled %d of %d earlier bookings", r.priorCancel, r.priorN)
	case "customer_prior_bookings_log":
		return "Customer has little booking history"
	case "weekend":
		return "Weekend slot (Friday/Saturday)"
	case "evening_slot":
		return "Evening slot"
	case "price_log":
		return "Higher price than usual"
	case "provider_rating":
		return "Provider rating below average"
	case "via_assistant":
		return "Booked through the AI assistant"
	}
	return c.Feature
}

// UpcomingRisk scores the provider's upcoming bookings (highest risk first).
func (s *Service) UpcomingRisk(ctx context.Context, providerID uuid.UUID, limit int) ([]Risk, *ModelInfo, error) {
	m, info := s.loadModel(ctx)
	rows, err := s.pool.Query(ctx, featureSQL+` WHERE provider_id = $1 AND status IN ('pending', 'accepted', 'confirmed') AND starts_at > now()
		ORDER BY starts_at LIMIT 200`, providerID)
	if err != nil {
		return nil, nil, err
	}
	data, err := scanFeatures(rows)
	if err != nil {
		return nil, nil, err
	}
	out := []Risk{}
	for _, r := range data {
		risk := Risk{BookingID: r.id, Reference: r.reference, StartsAt: r.startsAt, Status: r.status, Factors: []string{}}
		if m != nil {
			risk.Probability = round2(m.Predict(r.x))
			for _, c := range m.Explain(r.x) {
				if c.Value > 0.15 && len(risk.Factors) < 3 {
					risk.Factors = append(risk.Factors, factorText(c, r))
				}
			}
		} else {
			// No trained model yet: transparent heuristic (documented as such in the model card).
			p := 0.1 + 0.5*r.x[5]
			if r.leadHours < 24 {
				p += 0.15
			}
			risk.Probability = round2(math.Min(p, 0.95))
			risk.Factors = append(risk.Factors, factorText(Contribution{Feature: "customer_prior_cancel_rate"}, r))
		}
		if len(risk.Factors) == 0 {
			risk.Factors = []string{"No strong risk signals"}
		}
		out = append(out, risk)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Probability > out[j].Probability })
	if len(out) > limit {
		out = out[:limit]
	}
	if info == nil {
		info = &ModelInfo{Name: ModelName, Method: "heuristic (no trained model yet)", Features: featureNames}
	}
	return out, info, nil
}
