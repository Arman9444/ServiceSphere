// Package recommendation implements personalised recommendations (AI feature 3).
//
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
package recommendation

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sort"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/ai/embedding"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/catalog"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
)

type Service struct {
	pool     *pgxpool.Pool
	store    *embedding.Store
	log      *slog.Logger
	switches FeatureSwitch
}

// FeatureSwitch reads an admin feature switch (llm.Router implements it).
type FeatureSwitch interface {
	FeatureOn(ctx context.Context, feature string) bool
}

// NewService creates the recommendation service. switches may be nil (always on).
func NewService(pool *pgxpool.Pool, store *embedding.Store, log *slog.Logger, switches FeatureSwitch) *Service {
	return &Service{pool: pool, store: store, log: log, switches: switches}
}

// personalised reports whether the admin switch allows using a customer's
// history (content-based and collaborative strategies).
func (s *Service) personalised(ctx context.Context) bool {
	return s.switches == nil || s.switches.FeatureOn(ctx, "recommendations")
}

// Item is one recommendation.
type Item struct {
	Service  catalog.Listing `json:"service"`
	Score    float64         `json:"score"`
	Strategy string          `json:"strategy"`
	Reasons  []string        `json:"reasons"`
}

// Meta describes how the list was produced.
type Meta struct {
	Strategy  string `json:"strategy"`
	ColdStart bool   `json:"cold_start"`
	Engine    string `json:"engine"`
}

type scored struct {
	id      uuid.UUID
	content float64
	collab  float64
	pop     float64
	total   float64
	rebook  bool              // the customer booked this before
	reasons map[string]string // strategy → reason
}

// historyItem is a service the user interacted with.
type historyItem struct {
	id     uuid.UUID
	title  string
	weight float64
	booked bool
}

// ForUser returns personalised recommendations (viewer may be nil).
func (s *Service) ForUser(ctx context.Context, viewer *auth.Principal, limit int) ([]Item, Meta, error) {
	limit = clampLimit(limit)
	meta := Meta{Strategy: "hybrid", Engine: "baseline"}
	pers := s.personalised(ctx)
	var hist []historyItem
	city := ""
	exclude := map[uuid.UUID]bool{}
	if viewer != nil && viewer.Role == auth.RoleCustomer && pers {
		var err error
		hist, exclude, err = s.history(ctx, viewer.UserID)
		if err != nil {
			return nil, meta, err
		}
		_ = s.pool.QueryRow(ctx, `SELECT coalesce(city, '') FROM customer_profiles WHERE user_id = $1`, viewer.UserID).Scan(&city)
	}
	cands := map[uuid.UUID]*scored{}
	get := func(id uuid.UUID) *scored {
		c, ok := cands[id]
		if !ok {
			c = &scored{id: id, reasons: map[string]string{}}
			cands[id] = c
		}
		return c
	}

	// Popularity (always computed; dominant for cold start).
	pop, err := s.popularity(ctx, city, 60)
	if err != nil {
		return nil, meta, err
	}
	for _, p := range pop {
		c := get(p.id)
		c.pop = p.score
		if city != "" && p.local {
			c.reasons["popularity"] = "Popular in " + city + " this month"
		} else {
			c.reasons["popularity"] = "Popular on ServiceSphere this month"
		}
	}

	if len(hist) == 0 {
		// Cold start, or personalisation switched off by an administrator.
		meta.ColdStart = pers
		meta.Strategy = "popularity"
		if viewer != nil && pers {
			// Use recent searches as a weak interest signal.
			if err := s.searchInterest(ctx, viewer.UserID, get); err != nil {
				s.log.Warn("search interest failed", "err", err)
			}
		}
	} else {
		if err := s.contentBased(ctx, hist, get); err != nil {
			s.log.Warn("content-based recommendations unavailable", "err", err)
		}
		if err := s.collaborative(ctx, viewer.UserID, hist, get); err != nil {
			return nil, meta, err
		}
	}

	bookedBefore := map[uuid.UUID]bool{}
	for _, h := range hist {
		if h.booked {
			bookedBefore[h.id] = true
		}
	}
	list := make([]*scored, 0, len(cands))
	for id, c := range cands {
		if exclude[id] {
			continue
		}
		c.rebook = bookedBefore[id]
		list = append(list, c)
	}
	normalize(list, func(c *scored) *float64 { return &c.content })
	normalize(list, func(c *scored) *float64 { return &c.collab })
	normalize(list, func(c *scored) *float64 { return &c.pop })
	for _, c := range list {
		if meta.ColdStart {
			c.total = 0.7*c.pop + 0.3*c.content
		} else {
			c.total = 0.45*c.content + 0.35*c.collab + 0.20*c.pop
		}
		if c.rebook {
			c.total *= 0.6 // surface new things first; repeat services still appear
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].total != list[j].total {
			return list[i].total > list[j].total
		}
		return list[i].id.String() < list[j].id.String()
	})
	return s.materialize(ctx, list, limit, meta)
}

// Similar returns services similar to one service ("You may also like").
func (s *Service) Similar(ctx context.Context, serviceID uuid.UUID, limit int) ([]Item, Meta, error) {
	limit = clampLimit(limit)
	meta := Meta{Strategy: "hybrid", Engine: "baseline"}
	var title string
	if err := s.pool.QueryRow(ctx, `SELECT title FROM services WHERE id = $1 AND deleted_at IS NULL`, serviceID).Scan(&title); err != nil {
		return nil, meta, apperr.NotFound("service")
	}
	cands := map[uuid.UUID]*scored{}
	get := func(id uuid.UUID) *scored {
		c, ok := cands[id]
		if !ok {
			c = &scored{id: id, reasons: map[string]string{}}
			cands[id] = c
		}
		return c
	}
	if vec, err := s.store.Vector(ctx, "service", serviceID); err == nil {
		hits, err := s.store.SearchVector(ctx, "service", vec, 40, nil)
		if err == nil {
			for _, h := range hits {
				if h.ID != serviceID && h.Score > 0.15 {
					c := get(h.ID)
					c.content = h.Score
					c.reasons["content"] = "Similar to " + title
				}
			}
		}
	}
	// Co-booking: customers who booked this service also booked …
	rows, err := s.pool.Query(ctx, `
		SELECT b2.service_id, count(DISTINCT b2.customer_id)::float8 /
		       sqrt(greatest((SELECT count(DISTINCT customer_id) FROM bookings WHERE service_id = b2.service_id AND status = 'completed'), 1))
		FROM bookings b1 JOIN bookings b2 ON b2.customer_id = b1.customer_id AND b2.service_id <> b1.service_id
		WHERE b1.service_id = $1 AND b1.status = 'completed' AND b2.status = 'completed'
		GROUP BY b2.service_id`, serviceID)
	if err != nil {
		return nil, meta, err
	}
	for rows.Next() {
		var id uuid.UUID
		var score float64
		if err := rows.Scan(&id, &score); err != nil {
			rows.Close()
			return nil, meta, err
		}
		c := get(id)
		c.collab = score
		c.reasons["collaborative"] = "Customers who booked " + title + " also booked this"
	}
	rows.Close()
	list := make([]*scored, 0, len(cands))
	for _, c := range cands {
		list = append(list, c)
	}
	normalize(list, func(c *scored) *float64 { return &c.content })
	normalize(list, func(c *scored) *float64 { return &c.collab })
	for _, c := range list {
		c.total = 0.6*c.content + 0.4*c.collab
	}
	sort.Slice(list, func(i, j int) bool { return list[i].total > list[j].total })
	return s.materialize(ctx, list, limit, meta)
}

func (s *Service) history(ctx context.Context, userID uuid.UUID) ([]historyItem, map[uuid.UUID]bool, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.title, sum(w)::float8, bool_or(booked), bool_or(recent)
		FROM (
			SELECT service_id, 3.0 AS w, true AS booked, starts_at > now() - interval '30 days' AS recent
			  FROM bookings WHERE customer_id = $1 AND status IN ('completed', 'confirmed', 'in_progress', 'accepted', 'pending')
			UNION ALL SELECT service_id, 2.0, false, false FROM favorite_services WHERE user_id = $1
			UNION ALL SELECT service_id, 1.0, false, false FROM recommendation_events
			  WHERE user_id = $1 AND event = 'click' AND created_at > now() - interval '90 days'
		) h JOIN services s ON s.id = h.service_id
		GROUP BY s.id, s.title ORDER BY sum(w) DESC LIMIT 50`, userID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []historyItem
	exclude := map[uuid.UUID]bool{}
	for rows.Next() {
		var h historyItem
		var recent bool
		if err := rows.Scan(&h.id, &h.title, &h.weight, &h.booked, &recent); err != nil {
			return nil, nil, err
		}
		if h.booked && recent {
			exclude[h.id] = true // just booked it; don't push it again
		}
		out = append(out, h)
	}
	return out, exclude, rows.Err()
}

type popItem struct {
	id    uuid.UUID
	score float64
	local bool
}

func (s *Service) popularity(ctx context.Context, city string, n int) ([]popItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id,
		       (count(b.id) FILTER (WHERE b.created_at > now() - interval '30 days') * 1.0
		        + ((s.rating_avg * s.rating_count + 4.0 * 5) / (s.rating_count + 5)) * 0.5)::float8 AS score,
		       ($1 <> '' AND lower(s.city) = lower($1)) AS local
		FROM services s JOIN provider_profiles p ON p.id = s.provider_id JOIN service_categories c ON c.id = s.category_id
		LEFT JOIN bookings b ON b.service_id = s.id AND b.status IN ('completed', 'confirmed', 'in_progress')
		WHERE `+catalog.PublicVisible+`
		GROUP BY s.id ORDER BY (($1 <> '' AND lower(s.city) = lower($1))) DESC, score DESC LIMIT $2`, city, n)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (popItem, error) {
		var p popItem
		err := r.Scan(&p.id, &p.score, &p.local)
		if p.local {
			p.score *= 1.3 // prefer what is available nearby
		}
		return p, err
	})
}

func (s *Service) contentBased(ctx context.Context, hist []historyItem, get func(uuid.UUID) *scored) error {
	var taste []float32
	var totalW float64
	vecs := map[uuid.UUID][]float32{}
	for _, h := range hist {
		v, err := s.store.Vector(ctx, "service", h.id)
		if err != nil || len(v) == 0 {
			continue
		}
		vecs[h.id] = v
		if taste == nil {
			taste = make([]float32, len(v))
		}
		for i := range v {
			taste[i] += float32(h.weight) * v[i]
		}
		totalW += h.weight
	}
	if totalW == 0 {
		return fmt.Errorf("no history embeddings")
	}
	hits, err := s.store.SearchVector(ctx, "service", taste, 60, nil)
	if err != nil {
		return err
	}
	for _, hit := range hits {
		if hit.Score <= 0.05 {
			continue
		}
		c := get(hit.ID)
		c.content = hit.Score
		// Explain with the single history item this candidate is closest to.
		hv, err := s.store.Vector(ctx, "service", hit.ID)
		if err != nil {
			continue
		}
		best, bestSim := "", -1.0
		for _, h := range hist {
			if h.id == hit.ID {
				continue // never explain an item by itself
			}
			if v, ok := vecs[h.id]; ok {
				if sim := dot(v, hv); sim > bestSim {
					bestSim = sim
					if h.booked {
						best = "Because you booked " + h.title
					} else {
						best = "Because you showed interest in " + h.title
					}
				}
			}
		}
		if best != "" {
			c.reasons["content"] = best
		}
	}
	return nil
}

func (s *Service) collaborative(ctx context.Context, userID uuid.UUID, hist []historyItem, get func(uuid.UUID) *scored) error {
	var booked []uuid.UUID
	titles := map[uuid.UUID]string{}
	for _, h := range hist {
		if h.booked {
			booked = append(booked, h.id)
			titles[h.id] = h.title
		}
	}
	if len(booked) == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, `
		WITH neighbours AS (
			SELECT DISTINCT b.customer_id, b.service_id AS via FROM bookings b
			WHERE b.service_id = ANY($2) AND b.customer_id <> $1 AND b.status = 'completed'
		)
		SELECT b.service_id, n.via, count(DISTINCT b.customer_id)::float8 /
		       sqrt(greatest((SELECT count(DISTINCT customer_id) FROM bookings WHERE service_id = b.service_id AND status = 'completed'), 1))
		FROM neighbours n JOIN bookings b ON b.customer_id = n.customer_id AND b.status = 'completed' AND b.service_id <> ALL($2)
		GROUP BY b.service_id, n.via`, userID, booked)
	if err != nil {
		return err
	}
	defer rows.Close()
	bestVia := map[uuid.UUID]float64{}
	for rows.Next() {
		var id, via uuid.UUID
		var score float64
		if err := rows.Scan(&id, &via, &score); err != nil {
			return err
		}
		c := get(id)
		c.collab += score
		if score > bestVia[id] {
			bestVia[id] = score
			c.reasons["collaborative"] = "Customers who booked " + titles[via] + " also booked this"
		}
	}
	return rows.Err()
}

func (s *Service) searchInterest(ctx context.Context, userID uuid.UUID, get func(uuid.UUID) *scored) error {
	var queries []string
	rows, err := s.pool.Query(ctx, `SELECT query FROM search_history WHERE user_id = $1 ORDER BY created_at DESC LIMIT 3`, userID)
	if err != nil {
		return err
	}
	queries, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(queries) == 0 {
		return err
	}
	for _, q := range queries {
		hits, err := s.store.Search(ctx, "service", q, 10, nil)
		if err != nil {
			return err
		}
		for _, h := range hits {
			if h.Score < 0.15 {
				continue
			}
			c := get(h.ID)
			if h.Score > c.content {
				c.content = h.Score
				c.reasons["content"] = fmt.Sprintf("Matches your recent search “%s”", q)
			}
		}
	}
	return nil
}

// materialize loads listings, applies diversity rules and builds reasons.
func (s *Service) materialize(ctx context.Context, list []*scored, limit int, meta Meta) ([]Item, Meta, error) {
	if len(list) > 120 {
		list = list[:120]
	}
	ids := make([]uuid.UUID, len(list))
	for i, c := range list {
		ids[i] = c.id
	}
	rows, err := s.pool.Query(ctx, catalog.ListingSelect+`WHERE s.id = ANY($1) AND `+catalog.PublicVisible, ids)
	if err != nil {
		return nil, meta, err
	}
	listings, err := catalog.CollectListings(rows)
	if err != nil {
		return nil, meta, err
	}
	byID := map[uuid.UUID]catalog.Listing{}
	for _, l := range listings {
		byID[l.ID] = l
	}
	perProvider := map[uuid.UUID]int{}
	perCategory := map[uuid.UUID]int{}
	out := []Item{}
	for _, c := range list {
		l, ok := byID[c.id]
		if !ok || perProvider[l.ProviderID] >= 2 || perCategory[l.CategoryID] >= 3 {
			continue
		}
		perProvider[l.ProviderID]++
		perCategory[l.CategoryID]++
		strategy, best := "popularity", 0.20*c.pop
		if v := 0.45 * c.content; v > best {
			strategy, best = "content", v
		}
		if v := 0.35 * c.collab; v > best {
			strategy = "collaborative"
		}
		var reasons []string
		if c.rebook {
			reasons = append(reasons, "You booked this before — book again")
		}
		for _, k := range []string{strategy, "content", "collaborative", "popularity"} {
			if r, ok := c.reasons[k]; ok && !contains(reasons, r) {
				reasons = append(reasons, r)
			}
		}
		if l.RatingCount >= 5 && l.RatingAvg >= 4.5 {
			reasons = append(reasons, fmt.Sprintf("Highly rated (%.1f★ from %d reviews)", l.RatingAvg, l.RatingCount))
		}
		if len(reasons) > 3 {
			reasons = reasons[:3]
		}
		if len(reasons) == 0 {
			reasons = []string{"Well-rated service in a category people book often"}
		}
		out = append(out, Item{Service: l, Score: math.Round(c.total*1000) / 1000, Strategy: strategy, Reasons: reasons})
		if len(out) == limit {
			break
		}
	}
	return out, meta, nil
}

// RecordEvent stores impression/click feedback (used for CTR and as a weak signal).
func (s *Service) RecordEvent(ctx context.Context, p auth.Principal, serviceID uuid.UUID, event, strategy string, position *int) error {
	v := validate.New()
	v.OneOf("event", event, "impression", "click")
	v.MaxLen("strategy", strategy, 40)
	if err := v.Err(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO recommendation_events (user_id, service_id, event, strategy, position)
		SELECT $1, $2, $3, $4, $5 WHERE EXISTS (SELECT 1 FROM services WHERE id = $2)`, p.UserID, serviceID, event, strategy, position)
	return err
}

func normalize(list []*scored, f func(*scored) *float64) {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, c := range list {
		v := *f(c)
		lo, hi = math.Min(lo, v), math.Max(hi, v)
	}
	for _, c := range list {
		p := f(c)
		if hi-lo < 1e-9 {
			if hi > 0 {
				*p = 1
			}
			continue
		}
		*p = (*p - lo) / (hi - lo)
	}
}

func dot(a, b []float32) float64 {
	var d float64
	for i := range a {
		d += float64(a[i]) * float64(b[i])
	}
	return d
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func clampLimit(n int) int {
	if n <= 0 {
		return 12
	}
	return min(n, 30)
}
