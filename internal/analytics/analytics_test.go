package analytics

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestHoltTracksTrendAndBeatsBaseline(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	var y []float64
	for i := 0; i < 30; i++ {
		y = append(y, 10+1.5*float64(i)+r.NormFloat64())
	}
	fc := FitHolt(y).Forecast(4)
	if fc[0].Value < 50 || fc[0].Value > 62 {
		t.Fatalf("first forecast %v not near trend (~55)", fc[0].Value)
	}
	if !(fc[3].Upper-fc[3].Lower > fc[0].Upper-fc[0].Lower) {
		t.Fatal("interval must widen with horizon")
	}
	bt := RunBacktest(y, 4)
	if bt == nil || !bt.Beats {
		t.Fatalf("Holt should beat the moving average on trending data: %+v", bt)
	}
}

func TestForecastNeverNegative(t *testing.T) {
	fc := FitHolt([]float64{9, 7, 5, 3, 2, 1, 0, 0}).Forecast(6)
	for _, p := range fc {
		if p.Value < 0 || p.Lower < 0 {
			t.Fatalf("negative forecast %+v", p)
		}
	}
}

func TestLogRegLearnsSignalAndAUC(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	var x [][]float64
	var y []float64
	for i := 0; i < 600; i++ {
		lead := r.Float64() * 200 // hours ahead
		noise := r.Float64()
		p := 1 / (1 + math.Exp(-(2 - lead/40))) // short lead → likely to cancel
		label := 0.0
		if r.Float64() < p {
			label = 1
		}
		x = append(x, []float64{lead, noise})
		y = append(y, label)
	}
	m := Train([]string{"lead", "noise"}, x, y, 400, 0.5, 0.001)
	if m.Weights[0] >= 0 {
		t.Fatalf("lead time should reduce risk, weight=%v", m.Weights[0])
	}
	if math.Abs(m.Weights[1]) > math.Abs(m.Weights[0])/3 {
		t.Fatalf("noise feature should matter little: %v", m.Weights)
	}
	scores := make([]float64, len(x))
	for i := range x {
		scores[i] = m.Predict(x[i])
	}
	if auc := AUC(scores, y); auc < 0.75 {
		t.Fatalf("AUC too low: %v", auc)
	}
	if got := AUC([]float64{0.1, 0.2, 0.8, 0.9}, []float64{0, 0, 1, 1}); got != 1 {
		t.Fatalf("perfect AUC = %v", got)
	}
}
