// Package search implements service discovery (AI feature 2: semantic search).
//
// A query goes through four steps:
//
//  1. Understand: nlp.Understand pulls filters out of natural language
//     ("AC not cooling in Mirpur under 2000 taka" → category ac-repair,
//     city Dhaka, max ৳2,000) and leaves the descriptive words.
//  2. Retrieve twice, inside the same filtered universe:
//     keyword — PostgreSQL full-text search (weighted title/tags/description)
//     plus trigram similarity on the title for typos;
//     semantic — nearest neighbours in the embeddings table (pgvector HNSW,
//     or the in-memory fallback).
//  3. Fuse with Reciprocal Rank Fusion (RRF, k=60) and blend in a small
//     quality prior (Bayesian rating), so relevance dominates but ties go to
//     better-rated providers.
//  4. Explain: every result carries human-readable reasons computed from the
//     actual match signals — never invented by a model.
package search

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/ai/embedding"
	"github.com/Arman9444/ServiceSphere/internal/ai/nlp"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/catalog"
	"github.com/Arman9444/ServiceSphere/internal/jobs"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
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

// NewService creates the search service. switches may be nil (always on).
func NewService(pool *pgxpool.Pool, store *embedding.Store, log *slog.Logger, switches FeatureSwitch) *Service {
	return &Service{pool: pool, store: store, log: log, switches: switches}
}

// Params are the public query parameters of GET /services.
type Params struct {
	Q             string
	Category      string
	City          string
	MinPriceCents int64
	MaxPriceCents int64
	MinRating     float64
	LocationType  string
	ProviderID    *uuid.UUID
	Sort          string // relevance | popular | rating | price_asc | price_desc | newest
	Mode          string // hybrid | keyword | semantic
	Infer         bool   // apply filters inferred from q
}

// Relevance explains why a result matched.
type Relevance struct {
	Score   float64  `json:"score"`
	Matched []string `json:"matched"`
	Reasons []string `json:"reasons"`
}

// Result is a listing plus its relevance (nil when there is no query).
type Result struct {
	catalog.Listing
	Relevance *Relevance `json:"relevance"`
}

// Meta is returned alongside results.
type Meta struct {
	Page       int                `json:"page"`
	PageSize   int                `json:"page_size"`
	Total      int64              `json:"total"`
	Mode       string             `json:"mode"`
	Engine     string             `json:"engine"`
	Understood *nlp.Understanding `json:"understood,omitempty"`
	Relaxed    []string           `json:"relaxed,omitempty"` // filters dropped because nothing matched
	Notice     string             `json:"notice,omitempty"`
}

// Engine reports "llm" when a model-based embedder is active, else "baseline".
func (s *Service) Engine() string {
	if s.store == nil || strings.HasPrefix(s.store.Embedder().Name(), "local:") {
		return "baseline"
	}
	return "llm"
}

const maxCandidates = 200

// filters builds the WHERE clause shared by every retrieval step.
type filters struct {
	conds []string
	args  []any
}

func (f *filters) add(cond string, v any) {
	f.args = append(f.args, v)
	f.conds = append(f.conds, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(f.args))))
}

func (f *filters) arg(v any) string {
	f.args = append(f.args, v)
	return "$" + strconv.Itoa(len(f.args))
}

func (f *filters) where() string {
	return " WHERE " + catalog.PublicVisible + " AND " + strings.Join(append([]string{"TRUE"}, f.conds...), " AND ")
}

func buildFilters(p Params) *filters {
	f := &filters{}
	if p.Category != "" {
		f.add("(c.slug = ? OR c.parent_id = (SELECT id FROM service_categories WHERE slug = ?))", p.Category)
		// the placeholder is reused twice; add() numbered both the same
	}
	if p.City != "" {
		f.add("(lower(s.city) = lower(?) OR s.location_type = 'remote')", p.City)
	}
	if p.MinPriceCents > 0 {
		f.add("s.price_cents >= ?", p.MinPriceCents)
	}
	if p.MaxPriceCents > 0 {
		f.add("s.price_cents <= ?", p.MaxPriceCents)
	}
	if p.MinRating > 0 {
		f.add("s.rating_avg >= ?", p.MinRating)
	}
	if p.LocationType != "" {
		f.add("s.location_type = ?", p.LocationType)
	}
	if p.ProviderID != nil {
		f.add("s.provider_id = ?", *p.ProviderID)
	}
	return f
}

const fromJoins = ` FROM services s JOIN provider_profiles p ON p.id = s.provider_id JOIN service_categories c ON c.id = s.category_id `

// bayes is the shared quality prior: a rating shrunk toward 4.0 with weight 5.
const bayes = `((s.rating_avg * s.rating_count + 4.0 * 5) / (s.rating_count + 5))`

// Search runs a query. viewer may be nil (anonymous).
func (s *Service) Search(ctx context.Context, viewer *auth.Principal, p Params, pg httpx.Pagination) ([]Result, Meta, error) {
	meta := Meta{Page: pg.Page, PageSize: pg.PageSize, Mode: p.Mode, Engine: s.Engine()}
	if meta.Mode == "" {
		meta.Mode = "hybrid"
	}
	q := strings.TrimSpace(p.Q)
	if len([]rune(q)) > 200 {
		return nil, meta, apperr.Validation(map[string]string{"q": "at most 200 characters"})
	}
	if q == "" {
		list, total, err := s.browse(ctx, p, pg)
		meta.Total = total
		out := make([]Result, len(list))
		for i := range list {
			out[i] = Result{Listing: list[i]}
		}
		return out, meta, err
	}

	semanticOff := false
	if meta.Mode != "keyword" && s.switches != nil && !s.switches.FeatureOn(ctx, "search") {
		// An administrator turned semantic matching off: keyword search only.
		meta.Mode, semanticOff = "keyword", true
	}

	u := nlp.Understand(q)
	meta.Understood = &u
	eff := p
	inferredCategory := false
	if p.Infer {
		if eff.Category == "" && u.Category != "" {
			eff.Category, inferredCategory = u.Category, true
		}
		if eff.City == "" && u.City != "" {
			eff.City = u.City
		}
		if eff.MaxPriceCents == 0 && u.MaxPriceCents > 0 {
			eff.MaxPriceCents = u.MaxPriceCents
		}
		if eff.MinPriceCents == 0 && u.MinPriceCents > 0 {
			eff.MinPriceCents = u.MinPriceCents
		}
		if eff.MinRating == 0 && u.MinRating > 0 {
			eff.MinRating = u.MinRating
		}
	}
	ranked, signals, err := s.retrieve(ctx, q, u, eff, meta.Mode)
	if err != nil {
		return nil, meta, err
	}
	if len(ranked) == 0 && inferredCategory {
		// The inferred category may be wrong ("screen" → phone, but it was a laptop). Relax it.
		eff.Category = ""
		meta.Relaxed = append(meta.Relaxed, "category")
		ranked, signals, err = s.retrieve(ctx, q, u, eff, meta.Mode)
		if err != nil {
			return nil, meta, err
		}
	}
	if !p.Infer {
		meta.Understood = &nlp.Understanding{Terms: u.Terms, Language: u.Language, Concepts: u.Concepts}
	} else if inferredCategory && slices.Contains(meta.Relaxed, "category") {
		meta.Understood.Category = ""
	}
	if slices.Contains(meta.Relaxed, "category") && p.Infer {
		meta.Notice = fmt.Sprintf("No %s services matched, so the category filter was removed. Showing the closest alternatives.", strings.ReplaceAll(u.Category, "-", " "))
	}
	if signals.semanticFailed {
		meta.Notice = "Semantic matching is temporarily unavailable; showing keyword matches."
	}
	if semanticOff {
		meta.Notice = "Semantic matching is turned off; showing keyword matches."
	}

	sortResults(ranked, p.Sort)
	meta.Total = int64(len(ranked))
	start := min(pg.Offset(), len(ranked))
	end := min(start+pg.Limit(), len(ranked))
	page := ranked[start:end]
	ids := make([]uuid.UUID, len(page))
	for i, r := range page {
		ids[i] = r.id
	}
	listings, err := s.byIDs(ctx, ids)
	if err != nil {
		return nil, meta, err
	}
	out := make([]Result, 0, len(page))
	for _, r := range page {
		l, ok := listings[r.id]
		if !ok {
			continue
		}
		out = append(out, Result{Listing: l, Relevance: explain(l, r, u, eff, inferredCategory)})
	}
	if pg.Page == 1 {
		s.recordHistory(ctx, viewer, q, p, meta.Mode, len(ranked))
	}
	return out, meta, nil
}

type candidate struct {
	id        uuid.UUID
	score     float64 // fused, 0..1
	keyword   float64 // ts_rank / trigram (0 = not matched)
	semantic  float64 // cosine (0 = not matched)
	inKeyword bool
	inSem     bool
	prior     float64
	price     int64
	rating    float64
	bookings  int
	created   time.Time
}

type retrieveSignals struct{ semanticFailed bool }

var reWord = regexp.MustCompile(`[\p{L}\p{N}\p{M}]+`)

// tsQuery builds an OR query over the descriptive words ("laptop | overheat").
func tsQuery(u nlp.Understanding, q string) string {
	var words []string
	seen := map[string]bool{}
	for _, w := range nlp.Words(q) {
		w = strings.Join(reWord.FindAllString(w, -1), "")
		if w == "" || len([]rune(w)) < 2 || seen[w] {
			continue
		}
		if _, err := strconv.Atoi(w); err == nil {
			continue
		}
		if !slices.Contains(u.Terms, nlp.Stem(w)) {
			continue // stopword, location or price word
		}
		seen[w] = true
		words = append(words, w+":*") // prefix match helps partial words
	}
	return strings.Join(words, " | ")
}

func (s *Service) retrieve(ctx context.Context, q string, u nlp.Understanding, p Params, mode string) ([]*candidate, retrieveSignals, error) {
	var sig retrieveSignals
	f := buildFilters(p)
	// Universe: every listing that passes the filters (with sort keys).
	rows, err := s.pool.Query(ctx, `SELECT s.id, `+bayes+`::float8, s.price_cents, s.rating_avg::float8, s.booking_count, s.created_at`+fromJoins+f.where(), f.args...)
	if err != nil {
		return nil, sig, err
	}
	universe := map[uuid.UUID]*candidate{}
	var allowed []uuid.UUID
	for rows.Next() {
		c := &candidate{}
		if err := rows.Scan(&c.id, &c.prior, &c.price, &c.rating, &c.bookings, &c.created); err != nil {
			rows.Close()
			return nil, sig, err
		}
		universe[c.id] = c
		allowed = append(allowed, c.id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, sig, err
	}
	if len(universe) == 0 {
		return nil, sig, nil
	}

	const k = 60.0
	fused := map[uuid.UUID]float64{}
	lists := 0

	if mode != "semantic" {
		lists++
		tq := tsQuery(u, q)
		kf := buildFilters(p)
		qArg := kf.arg(q)
		tsCond, tsRank := "FALSE", "0"
		if tq != "" {
			t := kf.arg(tq)
			tsCond = "s.search_tsv @@ to_tsquery('english', " + t + ")"
			tsRank = "ts_rank_cd(s.search_tsv, to_tsquery('english', " + t + "), 32)"
		}
		sql := `SELECT s.id, (` + tsRank + ` + 0.6 * similarity(s.title, ` + qArg + `))::float8 AS score` + fromJoins + kf.where() +
			` AND (` + tsCond + ` OR similarity(s.title, ` + qArg + `) > 0.25 OR c.name ILIKE '%' || ` + qArg + ` || '%')
			ORDER BY score DESC LIMIT ` + strconv.Itoa(maxCandidates)
		rows, err := s.pool.Query(ctx, sql, kf.args...)
		if err != nil {
			return nil, sig, fmt.Errorf("keyword search: %w", err)
		}
		rank := 0
		for rows.Next() {
			var id uuid.UUID
			var score float64
			if err := rows.Scan(&id, &score); err != nil {
				rows.Close()
				return nil, sig, err
			}
			if c, ok := universe[id]; ok {
				rank++
				c.inKeyword, c.keyword = true, score
				fused[id] += 1 / (k + float64(rank))
			}
		}
		rows.Close()
	}

	if mode != "keyword" && s.store != nil {
		lists++
		hits, err := s.store.Search(ctx, "service", q, maxCandidates, allowed)
		if err != nil {
			s.log.Warn("semantic search unavailable", "err", err)
			sig.semanticFailed = true
			lists--
		} else {
			floor := 0.12 // hashing embeddings: unrelated text scores ~0
			if s.Engine() == "llm" {
				floor = 0.35
			}
			if len(hits) > 0 {
				floor = max(floor, hits[0].Score*0.55) // relative cut-off: keep the clearly related ones
			}
			rank := 0
			for _, h := range hits {
				if h.Score < floor {
					break
				}
				if c, ok := universe[h.ID]; ok {
					rank++
					c.inSem, c.semantic = true, h.Score
					fused[h.ID] += 1 / (k + float64(rank))
				}
			}
		}
	}

	if lists == 0 {
		lists = 1
	}
	best := float64(lists) / (k + 1)
	var out []*candidate
	for id, f := range fused {
		c := universe[id]
		rel := f / best
		c.score = 0.85*rel + 0.15*(c.prior/5)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].id.String() < out[j].id.String()
	})
	return out, sig, nil
}

func sortResults(c []*candidate, by string) {
	less := map[string]func(a, b *candidate) bool{
		"rating":     func(a, b *candidate) bool { return a.prior > b.prior },
		"price_asc":  func(a, b *candidate) bool { return a.price < b.price },
		"price_desc": func(a, b *candidate) bool { return a.price > b.price },
		"popular":    func(a, b *candidate) bool { return a.bookings > b.bookings },
		"newest":     func(a, b *candidate) bool { return a.created.After(b.created) },
	}[by]
	if less != nil {
		sort.SliceStable(c, func(i, j int) bool { return less(c[i], c[j]) })
	}
}

// browse lists without a text query.
func (s *Service) browse(ctx context.Context, p Params, pg httpx.Pagination) ([]catalog.Listing, int64, error) {
	f := buildFilters(p)
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*)`+fromJoins+f.where(), f.args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := map[string]string{
		"rating":     bayes + ` DESC`,
		"price_asc":  `s.price_cents ASC`,
		"price_desc": `s.price_cents DESC`,
		"newest":     `s.created_at DESC`,
	}[p.Sort]
	if order == "" {
		order = `s.booking_count DESC, ` + bayes + ` DESC` // popular
	}
	lim, off := f.arg(pg.Limit()), f.arg(pg.Offset())
	rows, err := s.pool.Query(ctx, catalog.ListingSelect+strings.TrimPrefix(f.where(), " ")+` ORDER BY `+order+`, s.id LIMIT `+lim+` OFFSET `+off, f.args...)
	if err != nil {
		return nil, 0, err
	}
	list, err := catalog.CollectListings(rows)
	return list, total, err
}

func (s *Service) byIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]catalog.Listing, error) {
	out := map[uuid.UUID]catalog.Listing{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, catalog.ListingSelect+`WHERE s.id = ANY($1) AND `+catalog.PublicVisible, ids)
	if err != nil {
		return nil, err
	}
	list, err := catalog.CollectListings(rows)
	if err != nil {
		return nil, err
	}
	for _, l := range list {
		out[l.ID] = l
	}
	return out, nil
}

// explain turns match signals into reasons a person can check.
func explain(l catalog.Listing, c *candidate, u nlp.Understanding, p Params, inferredCategory bool) *Relevance {
	r := &Relevance{Score: round(c.score), Matched: []string{}, Reasons: []string{}}
	if c.inKeyword {
		r.Matched = append(r.Matched, "keyword")
		hay := map[string]bool{}
		for _, t := range nlp.Tokens(l.Title + " " + strings.Join(l.Tags, " ") + " " + l.Description) {
			hay[t] = true
		}
		var hit []string
		for _, w := range nlp.Words(p.Q) {
			if hay[nlp.Stem(w)] && slices.Contains(u.Terms, nlp.Stem(w)) && !slices.Contains(hit, w) {
				hit = append(hit, w)
			}
		}
		if len(hit) > 3 {
			hit = hit[:3]
		}
		if len(hit) > 0 {
			r.Reasons = append(r.Reasons, "Mentions "+quoteJoin(hit))
		} else {
			r.Reasons = append(r.Reasons, "Title closely resembles your search")
		}
	}
	if c.inSem {
		r.Matched = append(r.Matched, "semantic")
		if c.semantic >= 0.45 {
			r.Reasons = append(r.Reasons, "Closely related to what you described")
		} else {
			r.Reasons = append(r.Reasons, "Related in meaning to what you described")
		}
	}
	if inferredCategory && l.CategorySlug == u.Category && u.CategoryHint != "" {
		r.Reasons = append(r.Reasons, fmt.Sprintf("%s matches “%s”", l.CategoryName, u.CategoryHint))
	}
	if p.MaxPriceCents > 0 && l.PriceCents <= p.MaxPriceCents {
		r.Reasons = append(r.Reasons, "Within your "+taka(p.MaxPriceCents)+" budget")
	}
	if p.City != "" {
		if l.LocationType == "remote" {
			r.Reasons = append(r.Reasons, "Available remotely")
		} else {
			r.Reasons = append(r.Reasons, "Serves "+l.City)
		}
	}
	if l.RatingCount >= 3 && l.RatingAvg >= 4.3 {
		r.Reasons = append(r.Reasons, fmt.Sprintf("Rated %.1f★ by %d customers", l.RatingAvg, l.RatingCount))
	}
	return r
}

func quoteJoin(ws []string) string {
	q := make([]string, len(ws))
	for i, w := range ws {
		q[i] = "“" + w + "”"
	}
	return strings.Join(q, ", ")
}

func taka(cents int64) string {
	n := strconv.FormatInt(cents/100, 10)
	// Thousands separators (Western grouping keeps it simple and unambiguous).
	var b strings.Builder
	for i, ch := range n {
		if i > 0 && (len(n)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	return "৳" + b.String()
}

func round(f float64) float64 { return float64(int(f*1000+0.5)) / 1000 }

func (s *Service) recordHistory(ctx context.Context, viewer *auth.Principal, q string, p Params, mode string, n int) {
	var uid *uuid.UUID
	if viewer != nil {
		uid = &viewer.UserID
	}
	filters := map[string]any{"category": p.Category, "city": p.City, "max_price_cents": p.MaxPriceCents}
	_, err := s.pool.Exec(context.WithoutCancel(ctx), `INSERT INTO search_history (user_id, query, filters, mode, results_count) VALUES ($1, $2, $3, $4, $5)`,
		uid, nlp.Truncate(q, 200), filters, mode, n)
	if err != nil {
		s.log.Warn("search history insert failed", "err", err)
	}
}

// History returns the viewer's recent distinct queries.
func (s *Service) History(ctx context.Context, p auth.Principal) ([]map[string]any, error) {
	rows, err := s.pool.Query(ctx, `SELECT query, max(created_at) AS at FROM search_history WHERE user_id = $1
		GROUP BY query ORDER BY at DESC LIMIT 20`, p.UserID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (map[string]any, error) {
		var q string
		var at time.Time
		err := r.Scan(&q, &at)
		return map[string]any{"query": q, "created_at": at}, err
	})
}

func (s *Service) ClearHistory(ctx context.Context, p auth.Principal) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM search_history WHERE user_id = $1`, p.UserID)
	return err
}

// Suggestion lists for typeahead.
type Suggestions struct {
	Services   []map[string]any `json:"services"`
	Categories []map[string]any `json:"categories"`
	Providers  []map[string]any `json:"providers"`
}

func (s *Service) Suggest(ctx context.Context, q string) (*Suggestions, error) {
	q = strings.TrimSpace(q)
	out := &Suggestions{Services: []map[string]any{}, Categories: []map[string]any{}, Providers: []map[string]any{}}
	if len([]rune(q)) < 2 || len([]rune(q)) > 80 {
		return out, nil
	}
	collect := func(sql string, keys ...string) ([]map[string]any, error) {
		rows, err := s.pool.Query(ctx, sql, q)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (map[string]any, error) {
			vals := make([]any, len(keys))
			ptrs := make([]any, len(keys))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := r.Scan(ptrs...); err != nil {
				return nil, err
			}
			m := map[string]any{}
			for i, k := range keys {
				m[k] = vals[i]
			}
			return m, nil
		})
	}
	var err error
	if out.Services, err = collect(`SELECT s.id::text, s.slug, s.title`+fromJoins+` WHERE `+catalog.PublicVisible+`
		AND (s.title ILIKE $1 || '%' OR s.title ILIKE '% ' || $1 || '%' OR similarity(s.title, $1) > 0.3)
		ORDER BY similarity(s.title, $1) DESC, s.booking_count DESC LIMIT 5`, "id", "slug", "title"); err != nil {
		return nil, err
	}
	if out.Categories, err = collect(`SELECT slug, name FROM service_categories WHERE is_active
		AND (name ILIKE '%' || $1 || '%' OR name_bn ILIKE '%' || $1 || '%' OR EXISTS (SELECT 1 FROM unnest(keywords) k WHERE k ILIKE $1 || '%'))
		ORDER BY sort_order LIMIT 4`, "slug", "name"); err != nil {
		return nil, err
	}
	if out.Providers, err = collect(`SELECT slug, business_name FROM provider_profiles WHERE verification_status = 'approved'
		AND (business_name ILIKE '%' || $1 || '%' OR similarity(business_name, $1) > 0.3) ORDER BY rating_avg DESC LIMIT 4`, "slug", "business_name"); err != nil {
		return nil, err
	}
	return out, nil
}

// ---------- embedding maintenance ----------

const (
	JobEmbedService  = "embedding.service"
	JobEmbedBackfill = "embedding.backfill"
)

// ServiceText is what gets embedded for a listing: its own words plus its
// category name and the category's bilingual keywords.
const serviceTextSQL = `SELECT s.id, concat_ws('. ', s.title, c.name, c.name_bn, array_to_string(s.tags, ', '),
	       array_to_string(c.keywords, ', '), left(s.description, 1500), s.city)
	FROM services s JOIN service_categories c ON c.id = s.category_id `

// EmbedServicesJob (re)embeds the services named in the event, or deletes the
// vector of a service that is no longer public.
func (s *Service) EmbedServicesJob(ctx context.Context, job jobs.Job) error {
	var env struct {
		AggregateID string `json:"aggregate_id"`
	}
	if err := job.Decode(&env); err != nil {
		return jobs.Permanent(err)
	}
	id, err := uuid.Parse(env.AggregateID)
	if err != nil {
		return jobs.Permanent(err)
	}
	return s.embed(ctx, []uuid.UUID{id})
}

// BackfillJob embeds every public service that lacks a vector from the current model.
func (s *Service) BackfillJob(ctx context.Context, _ jobs.Job) error {
	rows, err := s.pool.Query(ctx, `SELECT s.id`+fromJoins+` WHERE `+catalog.PublicVisible)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	missing, err := s.store.Missing(ctx, "service", ids)
	if err != nil {
		return err
	}
	var todo []uuid.UUID
	for id := range missing {
		todo = append(todo, id)
	}
	if len(todo) == 0 {
		return nil
	}
	s.log.Info("embedding backfill", "services", len(todo), "model", s.store.Embedder().Name())
	return s.embed(ctx, todo)
}

func (s *Service) embed(ctx context.Context, ids []uuid.UUID) error {
	rows, err := s.pool.Query(ctx, serviceTextSQL+` JOIN provider_profiles p ON p.id = s.provider_id WHERE s.id = ANY($1) AND `+catalog.PublicVisible, ids)
	if err != nil {
		return err
	}
	docs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (embedding.Doc, error) {
		var d embedding.Doc
		err := r.Scan(&d.ID, &d.Text)
		return d, err
	})
	if err != nil {
		return err
	}
	public := map[uuid.UUID]bool{}
	for _, d := range docs {
		public[d.ID] = true
	}
	var gone []uuid.UUID
	for _, id := range ids {
		if !public[id] {
			gone = append(gone, id)
		}
	}
	if len(gone) > 0 {
		if err := s.store.Delete(ctx, "service", gone); err != nil {
			return err
		}
	}
	_, err = s.store.Upsert(ctx, "service", docs)
	return err
}
