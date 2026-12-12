// Package embedding turns text into vectors and stores/searches them.
//
// Three embedders implement llm.Embedder: Gemini, OpenAI (remote) and Local —
// a deterministic feature-hashing embedder that maps words AND bilingual
// service concepts into 768 dimensions. Local needs no network and makes
// "AC not cooling" land near "air conditioner servicing" and "এসি", which is
// enough for a useful offline semantic search; real model embeddings are
// better and are used automatically when a key is configured.
//
// The Store writes to the `embeddings` table, which is a pgvector column with
// HNSW indexes when the extension exists, or a real[] column otherwise (ADR-013).
package embedding

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/ai/llm"
	"github.com/Arman9444/ServiceSphere/internal/ai/nlp"
)

// Dims is the vector size used everywhere (ADR-012).
const Dims = 768

// ---------- Local embedder ----------

// Local is a deterministic hashing embedder.
type Local struct{}

func (Local) Name() string { return "local:hash-concepts-v1" }
func (Local) Dims() int    { return Dims }

func (l Local) Embed(_ context.Context, texts []string, _ llm.EmbedKind) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = l.Vector(t)
	}
	return out, nil
}

// Vector embeds one text. Feature weights: concept 3.0, implied category 1.5,
// token 1.0, token bigram 0.5, character trigram 0.25 (typo tolerance).
func (Local) Vector(text string) []float32 {
	feats := map[string]float64{}
	for _, c := range nlp.Concepts(text) {
		feats["c:"+c.ID] += 3
		if c.Category != "" {
			feats["k:"+c.Category] += 1.5
		}
	}
	toks := nlp.Tokens(text)
	for i, t := range toks {
		feats["t:"+t]++
		if i+1 < len(toks) {
			feats["b:"+t+"_"+toks[i+1]] += 0.5
		}
		r := []rune("^" + t + "$")
		for j := 0; j+3 <= len(r); j++ {
			feats["g:"+string(r[j:j+3])] += 0.25
		}
	}
	v := make([]float32, Dims)
	for f, w := range feats {
		h := fnv.New64a()
		_, _ = h.Write([]byte(f))
		sum := h.Sum64()
		idx := int(sum % Dims)
		sign := float32(1)
		if (sum>>63)&1 == 1 {
			sign = -1
		}
		val := w
		if w > 1 {
			val = 1 + math.Log(w) // sublinear: repeating a word helps, but less each time
		}
		v[idx] += sign * float32(val)
	}
	return llm.Normalize(v)
}

// FromConfig chooses the embedder: "auto" prefers Gemini, then OpenAI, then Local.
func FromConfig(provider string, gemini *llm.Gemini, openai *llm.OpenAI) llm.Embedder {
	switch provider {
	case "local":
		return Local{}
	case "gemini":
		if gemini != nil {
			return gemini.Embedder(Dims)
		}
	case "openai":
		if openai != nil {
			return openai.Embedder(Dims)
		}
	default:
		if gemini != nil {
			return gemini.Embedder(Dims)
		}
		if openai != nil {
			return openai.Embedder(Dims)
		}
	}
	return Local{}
}

// ---------- Store ----------

// Hit is one nearest-neighbour result.
type Hit struct {
	ID    uuid.UUID
	Score float64 // cosine similarity, -1..1
}

// Store persists and searches embeddings.
type Store struct {
	pool     *pgxpool.Pool
	log      *slog.Logger
	emb      llm.Embedder
	pgvector bool

	mu    sync.Mutex
	cache map[string]*memIndex // real[] fallback: per entity type, loaded lazily
}

type memIndex struct {
	loaded time.Time
	ids    []uuid.UUID
	vecs   [][]float32
}

// NewStore detects whether the embeddings column is pgvector or real[].
func NewStore(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger, emb llm.Embedder) (*Store, error) {
	var typ string
	err := pool.QueryRow(ctx, `SELECT format_type(atttypid, atttypmod) FROM pg_attribute
		WHERE attrelid = 'embeddings'::regclass AND attname = 'embedding'`).Scan(&typ)
	if err != nil {
		return nil, fmt.Errorf("detect embeddings column: %w", err)
	}
	s := &Store{pool: pool, log: log, emb: emb, pgvector: strings.HasPrefix(typ, "vector"), cache: map[string]*memIndex{}}
	return s, nil
}

// Embedder returns the active embedder.
func (s *Store) Embedder() llm.Embedder { return s.emb }

// UsesPgvector reports the storage mode (shown on the admin system page).
func (s *Store) UsesPgvector() bool { return s.pgvector }

// Doc is one entity to embed.
type Doc struct {
	ID   uuid.UUID
	Text string
}

// Upsert embeds and stores docs, skipping those whose text and model are unchanged.
func (s *Store) Upsert(ctx context.Context, entityType string, docs []Doc) (int, error) {
	if len(docs) == 0 {
		return 0, nil
	}
	model := s.emb.Name()
	hashes := make([][]byte, len(docs))
	ids := make([]uuid.UUID, len(docs))
	for i, d := range docs {
		h := sha256.Sum256([]byte(model + "\x00" + d.Text))
		hashes[i], ids[i] = h[:], d.ID
	}
	existing := map[uuid.UUID]string{}
	rows, err := s.pool.Query(ctx, `SELECT entity_id, encode(content_hash, 'hex') FROM embeddings WHERE entity_type = $1 AND entity_id = ANY($2)`, entityType, ids)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var id uuid.UUID
		var h string
		if err := rows.Scan(&id, &h); err != nil {
			rows.Close()
			return 0, err
		}
		existing[id] = h
	}
	rows.Close()

	var todo []int
	for i := range docs {
		if existing[docs[i].ID] != fmt.Sprintf("%x", hashes[i]) {
			todo = append(todo, i)
		}
	}
	const batch = 50
	for start := 0; start < len(todo); start += batch {
		end := min(start+batch, len(todo))
		texts := make([]string, 0, end-start)
		for _, i := range todo[start:end] {
			texts = append(texts, nlp.Truncate(docs[i].Text, 6000))
		}
		vecs, err := s.emb.Embed(ctx, texts, llm.EmbedDocument)
		if err != nil {
			return start, err
		}
		for j, i := range todo[start:end] {
			if err := s.write(ctx, entityType, docs[i].ID, model, hashes[i], vecs[j]); err != nil {
				return start + j, err
			}
		}
	}
	if len(todo) > 0 {
		s.invalidate(entityType)
	}
	return len(todo), nil
}

func (s *Store) write(ctx context.Context, entityType string, id uuid.UUID, model string, hash []byte, vec []float32) error {
	if len(vec) != Dims {
		return fmt.Errorf("embedding has %d dims, want %d", len(vec), Dims)
	}
	var arg any = vec
	cast := "::real[]"
	if s.pgvector {
		arg, cast = VectorLiteral(vec), "::vector"
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO embeddings (entity_type, entity_id, model, content_hash, embedding)
		VALUES ($1, $2, $3, $4, $5`+cast+`)
		ON CONFLICT (entity_type, entity_id) DO UPDATE SET model = EXCLUDED.model, content_hash = EXCLUDED.content_hash,
		    embedding = EXCLUDED.embedding, updated_at = now()`, entityType, id, model, hash, arg)
	return err
}

// Delete removes embeddings for entities.
func (s *Store) Delete(ctx context.Context, entityType string, ids []uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM embeddings WHERE entity_type = $1 AND entity_id = ANY($2)`, entityType, ids)
	s.invalidate(entityType)
	return err
}

// Missing returns how many of the given IDs lack an embedding from the current model.
func (s *Store) Missing(ctx context.Context, entityType string, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	have := map[uuid.UUID]bool{}
	rows, err := s.pool.Query(ctx, `SELECT entity_id FROM embeddings WHERE entity_type = $1 AND model = $2 AND entity_id = ANY($3)`, entityType, s.emb.Name(), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		have[id] = true
	}
	missing := map[uuid.UUID]bool{}
	for _, id := range ids {
		if !have[id] {
			missing[id] = true
		}
	}
	return missing, rows.Err()
}

// ErrNoQueryVector is returned when the query could not be embedded.
var ErrNoQueryVector = errors.New("embedding: query could not be embedded")

// Search returns the k nearest entities to query. allowed (optional) restricts
// results to those IDs — used for access control (RAG visibility) and for
// "active services only".
func (s *Store) Search(ctx context.Context, entityType, query string, k int, allowed []uuid.UUID) ([]Hit, error) {
	vecs, err := s.emb.Embed(ctx, []string{query}, llm.EmbedQuery)
	if err != nil || len(vecs) != 1 {
		return nil, fmt.Errorf("%w: %v", ErrNoQueryVector, err)
	}
	return s.SearchVector(ctx, entityType, vecs[0], k, allowed)
}

// SearchVector is Search with a precomputed query vector.
func (s *Store) SearchVector(ctx context.Context, entityType string, q []float32, k int, allowed []uuid.UUID) ([]Hit, error) {
	model := s.emb.Name()
	if s.pgvector {
		sql := `SELECT entity_id, 1 - (embedding <=> $1::vector) FROM embeddings WHERE entity_type = $2 AND model = $3`
		args := []any{VectorLiteral(q), entityType, model}
		if allowed != nil {
			sql += ` AND entity_id = ANY($5)`
		}
		sql += ` ORDER BY embedding <=> $1::vector LIMIT $4`
		args = append(args, k)
		if allowed != nil {
			args = append(args, allowed)
		}
		rows, err := s.pool.Query(ctx, sql, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []Hit
		for rows.Next() {
			var h Hit
			if err := rows.Scan(&h.ID, &h.Score); err != nil {
				return nil, err
			}
			out = append(out, h)
		}
		return out, rows.Err()
	}

	idx, err := s.index(ctx, entityType, model)
	if err != nil {
		return nil, err
	}
	var allow map[uuid.UUID]bool
	if allowed != nil {
		allow = make(map[uuid.UUID]bool, len(allowed))
		for _, id := range allowed {
			allow[id] = true
		}
	}
	hits := make([]Hit, 0, len(idx.ids))
	for i, id := range idx.ids {
		if allow != nil && !allow[id] {
			continue
		}
		hits = append(hits, Hit{ID: id, Score: dot(q, idx.vecs[i])})
	}
	sort.Slice(hits, func(a, b int) bool { return hits[a].Score > hits[b].Score })
	if len(hits) > k {
		hits = hits[:k]
	}
	return hits, nil
}

// Vector returns the stored vector of one entity (used for "similar items").
func (s *Store) Vector(ctx context.Context, entityType string, id uuid.UUID) ([]float32, error) {
	var vec []float32
	if s.pgvector {
		var txt string
		if err := s.pool.QueryRow(ctx, `SELECT embedding::text FROM embeddings WHERE entity_type = $1 AND entity_id = $2 AND model = $3`,
			entityType, id, s.emb.Name()).Scan(&txt); err != nil {
			return nil, err
		}
		return ParseVectorLiteral(txt)
	}
	err := s.pool.QueryRow(ctx, `SELECT embedding FROM embeddings WHERE entity_type = $1 AND entity_id = $2 AND model = $3`,
		entityType, id, s.emb.Name()).Scan(&vec)
	return vec, err
}

// index loads the fallback in-memory index (refreshed every 5 minutes or on write).
func (s *Store) index(ctx context.Context, entityType, model string) (*memIndex, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if idx, ok := s.cache[entityType]; ok && time.Since(idx.loaded) < 5*time.Minute {
		return idx, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT entity_id, embedding FROM embeddings WHERE entity_type = $1 AND model = $2`, entityType, model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	idx := &memIndex{loaded: time.Now()}
	for rows.Next() {
		var id uuid.UUID
		var v []float32
		if err := rows.Scan(&id, &v); err != nil {
			return nil, err
		}
		idx.ids = append(idx.ids, id)
		idx.vecs = append(idx.vecs, v)
	}
	s.cache[entityType] = idx
	return idx, rows.Err()
}

func (s *Store) invalidate(entityType string) {
	s.mu.Lock()
	delete(s.cache, entityType)
	s.mu.Unlock()
}

func dot(a, b []float32) float64 {
	var d float64
	for i := range a {
		d += float64(a[i]) * float64(b[i])
	}
	return d
}

// VectorLiteral formats a vector for pgvector: "[0.1,0.2,...]".
func VectorLiteral(v []float32) string {
	var b strings.Builder
	b.Grow(len(v) * 10)
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(x), 'g', 7, 32))
	}
	b.WriteByte(']')
	return b.String()
}

// ParseVectorLiteral parses pgvector's text output.
func ParseVectorLiteral(s string) ([]float32, error) {
	s = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(s), "["), "]")
	parts := strings.Split(s, ",")
	out := make([]float32, len(parts))
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 32)
		if err != nil {
			return nil, err
		}
		out[i] = float32(f)
	}
	return out, nil
}
