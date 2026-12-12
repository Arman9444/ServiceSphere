# 13 — Recommendation and Machine Learning

## What problem it solves

Not every "smart" feature needs a large language model. Many valuable ones are classic data problems:

- **Recommendations:** "services you might need", "customers who booked this also booked...".
- **Forecasting:** "how many bookings will we get next month?"
- **Risk prediction:** "how likely is this booking to be cancelled?"
- **Anomaly and fraud detection:** "is this burst of 5-star reviews from new accounts genuine?"

These features need to be **explainable** (why did you show me this?), **measurable** (is it better than a naive guess?), and **safe** (a wrong prediction must not punish an innocent user). ServiceSphere builds them from classic, readable algorithms in plain Go, with no ML library.

## How ServiceSphere does it

### 1. Hybrid recommendations (`internal/recommendation/recommendation.go`)

The package comment lists the whole design:

```go
// Four classic strategies, no LLM:
//
//   - content-based: the customer's taste vector is the weighted mean of the
//     embeddings of services they booked (×3), favourited (×2) or clicked (×1);
//     candidates are its nearest neighbours.
//   - collaborative (item-item): "customers who booked X also booked Y",
//     scored by co-occurrence normalised by popularity (cosine on the
//     customer×service matrix).
//   - popularity: completed bookings in the last 30 days, in the customer's city.
//   - hybrid: 0.45·content + 0.35·collaborative + 0.20·popularity after
//     min-max scaling, then a diversity pass (≤2 per provider, ≤3 per category).
//
// Cold start (no history) falls back to popularity blended with recent
// search interests. Every reason shown to the user names the real signal.
```

How the pieces fit together:

```mermaid
flowchart LR
    H["History: bookings ×3,<br/>favourites ×2, clicks ×1"] --> CB["Content-based<br/>(taste vector → nearest services)"]
    H --> CF["Collaborative item-item<br/>(co-bookings)"]
    P["Popularity, last 30 days<br/>(local services ×1.3)"] --> MIX
    CB --> N["min-max normalise each"] --> MIX["0.45·content + 0.35·collab + 0.20·pop"]
    CF --> N
    MIX --> D["Diversity: ≤2 per provider, ≤3 per category"] --> R["Results + reasons"]
```

Details worth noticing:

- **Min-max normalisation** before mixing. The three scores live on different scales, so each list is scaled to 0..1 first. Otherwise one signal would dominate by accident.
- **Cold start.** A brand-new customer has no history, so the mix becomes `0.7 × popularity + 0.3 × content`, where "content" comes from their recent searches.
- **The admin switch.** The `recommendations` feature switch (chapter 10) needs no LLM. The service reads it through `FeatureOn` in `personalised(ctx)`. When an admin turns it off, `ForUser` does not read the customer's history, profile city or searches at all, and returns `strategy: "popularity"` only. That is privacy by construction: the switch stops the data from being *read*, not just from being shown. `TestSearchAndRecommendationSwitches` checks this.
- **Repeat services** are scaled by 0.6 ("surface new things first; repeat services still appear"), and services booked very recently are excluded.
- **Diversity pass.** Without it, one popular provider with ten listings could fill the whole list.
- **"Similar services"** uses `0.6 × content + 0.4 × co-booking`.
- **Reasons** name the strongest real signal for each item (popularity, similarity, or "customers who booked X"), so the UI never shows an invented explanation.
- **Events** (`RecordEvent`) store clicks and other interactions in `recommendation_events` for the next round.

Content-based scoring reuses the embeddings from chapter 11, which means it uses the hashing embedder by default. Its quality is limited by the concept lexicon.

### 2. Forecasting with Holt's damped trend (`internal/analytics/forecast.go`)

```go
// Forecasting (AI feature 8) uses classical statistics, not an LLM:
// Holt's linear exponential smoothing with a damped trend, its parameters
// chosen by grid search on one-step-ahead error, prediction intervals from
// the residual standard deviation, and an honest backtest against a naive
// moving-average baseline on held-out weeks.
```

In plain words:

- **Exponential smoothing** keeps a running *level* (where are we now?) and *trend* (how fast is it changing?). New data moves them by a fraction: `alpha` for the level and `beta` for the trend.
- **Damping** (`phi = 0.9`) makes the trend fade over the forecast horizon, so a few good weeks are not extrapolated to infinity.
- **Grid search:** `FitHolt` tries alpha in {0.1 … 0.8} and beta in {0.01 … 0.3} and keeps the pair with the smallest one-step-ahead squared error.
- **Prediction interval:** roughly `±1.96 × σ × √k` for k steps ahead, clamped at 0 because bookings cannot be negative (`TestForecastNeverNegative`).
- **Backtest:** hold out the last weeks, fit on the rest, and compare **WAPE** (`Σ|error| / Σ|actual|`) against a 4-week moving average. The comment explains the choice of metric: "WAPE is used instead of MAPE because weekly counts can be zero" (MAPE divides by each actual value). The result reports `beats_baseline` honestly. A model that cannot beat a moving average should not be trusted.

### 3. Cancellation risk with logistic regression (`logreg.go`, `model.go`)

**Logistic regression** predicts a probability: `p = sigmoid(w · x + b)`. ServiceSphere implements it, together with prediction, explanation and AUC, in a 130-line file. The training loop:

```go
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
```

- **Batch gradient descent** with an **L2 penalty** (`l2 × weight`) to keep the weights small and reduce overfitting.
- **Standardised features** (subtract the mean, divide by the standard deviation), so one feature's units do not dominate.
- **Bias initialised to the base-rate log-odds**: "Start the bias at the log-odds of the base rate for faster convergence."

The eight features (`model.go`) are `lead_time_log_hours`, `weekend` (Friday or Saturday, the Bangladeshi weekend), `evening_slot`, `price_log`, `customer_prior_bookings_log`, `customer_prior_cancel_rate` (smoothed as `(c+1)/(n+4)`), `provider_rating` and `via_assistant`.

**No data leakage.** A feature must only use what was known *when the booking was made*. The SQL uses a window that counts only the customer's earlier bookings:

```sql
WINDOW w AS (PARTITION BY b.customer_id ORDER BY b.created_at ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING)
```

Without `AND 1 PRECEDING`, a booking's own cancellation would leak into its "prior cancel rate", and the model would look brilliant in testing and fail in reality.

**What counts as a cancellation.** The label is `cancelled` (1) versus `completed` (0). `TrainModel` selects only those two statuses:

```go
// Label: cancelled (1) vs completed (0). Expired and rejected requests never
// became firm bookings, so they are not cancellations and are left out.
rows, err := pool.Query(ctx, featureSQL+` WHERE status IN ('completed', 'cancelled') ORDER BY created_at`)
```

The `customer_prior_cancel_rate` feature counts only earlier bookings with status `cancelled`. A request that the *provider* never answered (expired) or turned down (rejected) says nothing about the customer, so it must not count against them. Choosing the label is a modelling decision, and here it is also a fairness decision.

**Training rules** (`TrainModel`):

1. Refuse to train with fewer than 60 samples, or fewer than 10 positives or 10 negatives.
2. Split 80/20 in order: train on the first 80%, evaluate on the last 20%.
3. Report **AUC** on the hold-out set *and* the AUC of a one-feature baseline (the customer's prior cancel rate alone).
4. Retrain on all the data and store a new version in `ml_models` with its metrics.

**The model has to earn its place.** When `loadModel` reads the latest version, it compares the stored hold-out AUC with the baseline AUC. If the model is not better (`AUC <= BaselineAUC`), it is **not used**. The transparent heuristic scores bookings instead, and the model card says so:

```go
info.Method = fmt.Sprintf("heuristic (trained model v%d did not beat the baseline: AUC %.3f vs %.3f)", info.Version, info.AUC, info.BaselineAUC)
```

This is the same idea as the forecast's `beats_baseline`: a model that cannot beat a simple rule on held-out data should not be making decisions.

**AUC** (area under the ROC curve) is "the probability a random positive is ranked above a random negative". 0.5 means no skill and 1.0 is perfect. `AUC` handles tied scores, and `TestLogRegLearnsSignalAndAUC` checks that it learns a planted signal (AUC ≥ 0.75).

**Explainability:** `Explain` returns each feature's contribution (`weight × standardised value`), for example "booked less than 24 hours ahead raised the risk". When no trained model exists yet, `UpcomingRisk` uses a heuristic and labels it `"heuristic (no trained model yet)"`. When a trained model lost to the baseline, the label says that instead (see above). The method is never hidden.

### 4. Fraud detection with explainable rules (`internal/fraud/fraud.go`)

```go
// Package fraud detects suspicious activity with explainable rules
// (AI feature 12). Every flag carries a plain-language explanation and the
// evidence behind it, and waits for a human administrator. The package never
// suspends accounts, hides content or blocks payments on its own.
```

There are eight rules:

| Rule | Signal |
|---|---|
| `review_burst` | 5+ reviews for a provider in 24 h, mostly from accounts younger than 14 days |
| `shared_ip_reviews` | Several reviewers sharing an IP address |
| `customer_cancellation_abuse` | 4+ cancellations in 30 days and at least 60% of the customer's bookings |
| `provider_cancellations` | A provider cancelling 3+ paid bookings in 30 days |
| `payment_failure_burst` | 5+ failed payments in 24 h |
| `refund_rate_outlier` | A refund rate more than 2.5 standard deviations above the mean (min. 5 paid bookings) |
| `rating_sentiment_mismatch` | Star rating disagrees strongly with the text's sentiment |
| `booking_velocity` | 6+ bookings in one hour |

The `fraud.scan` job runs every 6 hours. `upsert` writes at most one **open** flag per subject and rule (a partial unique index). If an admin **dismissed** a similar flag in the last 14 days, it is not re-raised unless the new score is higher, so admins do not have to dismiss the same false positive daily. `TestScanFlagsExplainsAndNeverPunishes` checks that flags carry explanations and that no account is suspended.

## Why this design over alternatives

- **Classic algorithms over deep learning:** the data is small (a marketplace, not a social network), everything must be explainable to users and admins, and the code must run anywhere with no GPU and no Python service.
- **Always compare against a naive baseline** (moving average, single-feature AUC). Without one, "AUC 0.71" or "WAPE 0.18" means nothing.
- **Rules plus human review for fraud** instead of automatic bans: false positives in fraud detection hurt real people. A rule is easy to explain, tune and audit; an opaque model is not.
- **Hybrid recommendations:** each strategy covers another's blind spot. Content-based works for niche tastes, collaborative finds non-obvious pairs, and popularity handles cold start.

## Common mistakes

- **Data leakage**: using information from the future (or the label itself) as a feature.
- **A careless label.** Counting expired or rejected requests as "customer cancelled" would blame customers for providers' silence.
- **Shipping a model because it trained.** If it does not beat the simple baseline on held-out data, keep the baseline.
- **Random train/test splits on time-series data.** Use a time-ordered split.
- **Mixing scores on different scales** without normalising.
- **Reporting accuracy on imbalanced data.** If 10% of bookings cancel, a model that always says "no" is 90% accurate. Use AUC, precision and recall instead.
- **Auto-punishing on a model score.**
- **Recommending only the most popular items**, so the rich get richer and new providers never get seen.

## Try it yourself

1. Run `go test ./internal/analytics -v` and read the AUC and WAPE checks.
2. Seed the demo data (`go run ./cmd/seed`), log in as a provider, and open the cancellation-risk view. Is it a trained model or the heuristic? Check `SELECT name, version, metrics FROM ml_models;`.
3. Change the hybrid weights to `0.2 / 0.2 / 0.6` in a scratch copy and compare a customer's recommendations. What gets worse?
4. Remove `AND 1 PRECEDING` from the window in a scratch copy, retrain, and compare the AUC. Explain why it went up, and why that is bad.
5. As an admin, run a fraud scan on demand (`POST /api/v1/admin/fraud/scan`), then read the flags and their explanations (`GET /api/v1/admin/fraud/flags`).

## Self-check questions

1. Why are the three recommendation scores min-max normalised before mixing?
2. What does damping (`phi = 0.9`) do in Holt's method?
3. Why does `TrainModel` compute a baseline AUC from a single feature?
4. Explain data leakage using the `customer_prior_cancel_rate` feature as the example.
5. Why does the fraud package never suspend accounts on its own?
