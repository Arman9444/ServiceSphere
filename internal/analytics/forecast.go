package analytics

import (
	"math"
)

// Forecasting (AI feature 8) uses classical statistics, not an LLM:
// Holt's linear exponential smoothing with a damped trend, its parameters
// chosen by grid search on one-step-ahead error, prediction intervals from
// the residual standard deviation, and an honest backtest against a naive
// moving-average baseline on held-out weeks.

// HoltModel is a fitted damped-trend Holt model.
type HoltModel struct {
	Alpha, Beta, Phi float64
	Level, Trend     float64
	Sigma            float64 // std-dev of one-step residuals
}

// FitHolt chooses alpha/beta by minimising one-step squared error.
func FitHolt(y []float64) HoltModel {
	best := HoltModel{Alpha: 0.5, Beta: 0.1, Phi: 0.9}
	bestSSE := math.Inf(1)
	if len(y) < 3 {
		m := HoltModel{Alpha: 0.5, Beta: 0.1, Phi: 0.9}
		if len(y) > 0 {
			m.Level = mean(y)
		}
		m.Sigma = stddev(y)
		return m
	}
	for _, a := range []float64{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.8} {
		for _, b := range []float64{0.01, 0.05, 0.1, 0.2, 0.3} {
			m, sse := runHolt(y, a, b, 0.9)
			if sse < bestSSE {
				best, bestSSE = m, sse
			}
		}
	}
	return best
}

func runHolt(y []float64, alpha, beta, phi float64) (HoltModel, float64) {
	level := y[0]
	trend := (y[min(len(y)-1, 3)] - y[0]) / float64(min(len(y)-1, 3))
	var sse float64
	var resid []float64
	for t := 1; t < len(y); t++ {
		pred := level + phi*trend
		e := y[t] - pred
		resid = append(resid, e)
		sse += e * e
		newLevel := alpha*y[t] + (1-alpha)*(level+phi*trend)
		trend = beta*(newLevel-level) + (1-beta)*phi*trend
		level = newLevel
	}
	return HoltModel{Alpha: alpha, Beta: beta, Phi: phi, Level: level, Trend: trend, Sigma: stddev(resid)}, sse
}

// Point is one forecast step with a ~95% interval. Values never go below zero.
type Point struct {
	Value, Lower, Upper float64
}

// Forecast predicts h steps ahead.
func (m HoltModel) Forecast(h int) []Point {
	out := make([]Point, h)
	damp := 0.0
	for k := 1; k <= h; k++ {
		damp += math.Pow(m.Phi, float64(k))
		v := m.Level + damp*m.Trend
		width := 1.96 * m.Sigma * math.Sqrt(float64(k))
		out[k-1] = Point{Value: math.Max(0, v), Lower: math.Max(0, v-width), Upper: math.Max(0, v+width)}
	}
	return out
}

// Backtest holds out the last `holdout` values, fits on the rest and compares
// the weighted absolute percentage error (WAPE = Σ|error| / Σ|actual|) of
// Holt against a 4-week moving average. WAPE is used instead of MAPE
// because weekly counts can be zero.
type Backtest struct {
	Metric        string  `json:"metric"`
	HoldoutWeeks  int     `json:"holdout_weeks"`
	Error         float64 `json:"error"`
	Baseline      string  `json:"baseline"`
	BaselineError float64 `json:"baseline_error"`
	Beats         bool    `json:"beats_baseline"`
}

func RunBacktest(y []float64, holdout int) *Backtest {
	if len(y) < holdout+6 {
		return nil
	}
	train, test := y[:len(y)-holdout], y[len(y)-holdout:]
	fc := FitHolt(train).Forecast(holdout)
	ma := mean(train[len(train)-4:])
	var errM, errB, denom float64
	for i, actual := range test {
		errM += math.Abs(actual - fc[i].Value)
		errB += math.Abs(actual - ma)
		denom += math.Abs(actual)
	}
	if denom == 0 {
		return nil
	}
	b := &Backtest{Metric: "wape", HoldoutWeeks: holdout, Error: round3(errM / denom), Baseline: "moving_average_4", BaselineError: round3(errB / denom)}
	b.Beats = b.Error < b.BaselineError
	return b
}

func mean(x []float64) float64 {
	if len(x) == 0 {
		return 0
	}
	var s float64
	for _, v := range x {
		s += v
	}
	return s / float64(len(x))
}

func stddev(x []float64) float64 {
	if len(x) < 2 {
		return 0
	}
	m := mean(x)
	var s float64
	for _, v := range x {
		s += (v - m) * (v - m)
	}
	return math.Sqrt(s / float64(len(x)-1))
}

func round3(f float64) float64 { return math.Round(f*1000) / 1000 }
func round2(f float64) float64 { return math.Round(f*100) / 100 }
