package analytics

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Arman9444/ServiceSphere/internal/testutil"
)

// A stored cancellation model is used only when its holdout AUC beats the
// one-feature baseline; otherwise the transparent heuristic scores bookings
// and the model card says why.
func TestModelUsedOnlyWhenItBeatsTheBaseline(t *testing.T) {
	pool := testutil.NewDB(t)
	ctx := context.Background()
	params, _ := json.Marshal(&LogReg{Features: featureNames, Weights: make([]float64, len(featureNames)),
		Means: make([]float64, len(featureNames)), Stds: []float64{1, 1, 1, 1, 1, 1, 1, 1}})
	store := func(version int, auc, baseline float64) {
		t.Helper()
		metrics, _ := json.Marshal(map[string]float64{"auc": auc, "baseline_auc": baseline, "positive_rate": 0.1})
		if _, err := pool.Exec(ctx, `INSERT INTO ml_models (name, version, params, metrics, sample_count) VALUES ($1, $2, $3, $4, 100)`,
			ModelName, version, params, metrics); err != nil {
			t.Fatal(err)
		}
	}

	s := &Service{pool: pool}
	if m, info := s.loadModel(ctx); m != nil || info != nil {
		t.Fatalf("no stored model: got model=%v info=%+v", m != nil, info)
	}

	store(1, 0.58, 0.61)
	s = &Service{pool: pool}
	m, info := s.loadModel(ctx)
	if m != nil || info == nil || !strings.Contains(info.Method, "did not beat the baseline") || info.Version != 1 {
		t.Fatalf("worse-than-baseline model: model used=%v info=%+v", m != nil, info)
	}

	store(2, 0.74, 0.61)
	s = &Service{pool: pool}
	m, info = s.loadModel(ctx)
	if m == nil || info == nil || info.Version != 2 || !strings.HasPrefix(info.Method, "logistic_regression") {
		t.Fatalf("better-than-baseline model: model used=%v info=%+v", m != nil, info)
	}
}
