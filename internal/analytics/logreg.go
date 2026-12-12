package analytics

import (
	"math"
	"sort"
)

// LogReg is a small L2-regularised logistic regression trained with batch
// gradient descent on standardised features. It predicts the probability that
// a booking will be cancelled or expire, and its coefficients make every
// prediction explainable ("booked < 24 h ahead raised the risk").
type LogReg struct {
	Features []string  `json:"features"`
	Weights  []float64 `json:"weights"`
	Bias     float64   `json:"bias"`
	Means    []float64 `json:"means"`
	Stds     []float64 `json:"stds"`
}

// Train fits the model. x is rows×features, y is 0/1.
func Train(features []string, x [][]float64, y []float64, epochs int, lr, l2 float64) *LogReg {
	n, d := len(x), len(features)
	m := &LogReg{Features: features, Weights: make([]float64, d), Means: make([]float64, d), Stds: make([]float64, d)}
	for j := 0; j < d; j++ {
		col := make([]float64, n)
		for i := range x {
			col[i] = x[i][j]
		}
		m.Means[j], m.Stds[j] = mean(col), stddev(col)
		if m.Stds[j] == 0 {
			m.Stds[j] = 1
		}
	}
	z := make([][]float64, n)
	for i := range x {
		z[i] = m.standardize(x[i])
	}
	// Start the bias at the log-odds of the base rate for faster convergence.
	if p := mean(y); p > 0 && p < 1 {
		m.Bias = math.Log(p / (1 - p))
	}
	for e := 0; e < epochs; e++ {
		gw := make([]float64, d)
		var gb float64
		for i := range z {
			err := sigmoid(dotf(m.Weights, z[i])+m.Bias) - y[i]
			for j := range gw {
				gw[j] += err * z[i][j]
			}
			gb += err
		}
		for j := range m.Weights {
			m.Weights[j] -= lr * (gw[j]/float64(n) + l2*m.Weights[j])
		}
		m.Bias -= lr * gb / float64(n)
	}
	return m
}

func (m *LogReg) standardize(row []float64) []float64 {
	z := make([]float64, len(row))
	for j := range row {
		z[j] = (row[j] - m.Means[j]) / m.Stds[j]
	}
	return z
}

// Predict returns P(y=1).
func (m *LogReg) Predict(row []float64) float64 {
	return sigmoid(dotf(m.Weights, m.standardize(row)) + m.Bias)
}

// Contribution is one feature's push on the log-odds for a single prediction.
type Contribution struct {
	Feature string
	Value   float64 // weight × standardised value
}

// Explain returns per-feature contributions sorted by absolute size.
func (m *LogReg) Explain(row []float64) []Contribution {
	z := m.standardize(row)
	out := make([]Contribution, len(z))
	for j := range z {
		out[j] = Contribution{Feature: m.Features[j], Value: m.Weights[j] * z[j]}
	}
	sort.Slice(out, func(a, b int) bool { return math.Abs(out[a].Value) > math.Abs(out[b].Value) })
	return out
}

// AUC computes the area under the ROC curve (probability a random positive
// is ranked above a random negative). 0.5 = no skill.
func AUC(scores, labels []float64) float64 {
	type pair struct{ s, y float64 }
	ps := make([]pair, len(scores))
	for i := range scores {
		ps[i] = pair{scores[i], labels[i]}
	}
	sort.Slice(ps, func(a, b int) bool { return ps[a].s < ps[b].s })
	var pos, neg, rankSum float64
	for i := 0; i < len(ps); {
		j := i
		for j < len(ps) && ps[j].s == ps[i].s {
			j++
		}
		avgRank := float64(i+j+1) / 2 // 1-based average rank for ties
		for k := i; k < j; k++ {
			if ps[k].y == 1 {
				rankSum += avgRank
				pos++
			} else {
				neg++
			}
		}
		i = j
	}
	if pos == 0 || neg == 0 {
		return 0.5
	}
	return (rankSum - pos*(pos+1)/2) / (pos * neg)
}

func sigmoid(x float64) float64 { return 1 / (1 + math.Exp(-x)) }

func dotf(a, b []float64) float64 {
	var s float64
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}
