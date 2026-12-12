# 11 — RAG and Vector Databases

## What problem it solves

Customers ask policy questions: "How much refund do I get if I cancel less than 24 hours before?" "What payment methods are accepted?" A model on its own does not know ServiceSphere's policies, and it will happily invent a plausible answer. That is worse than no answer.

**Retrieval-Augmented Generation (RAG)** fixes this by:

1. **retrieving** the relevant passages from your own documents,
2. **generating** an answer *only* from those passages, with citations,
3. **refusing** when the documents do not contain the answer.

To retrieve by *meaning* and not only by exact words, you need **embeddings** (vectors) and a way to search them: a **vector index**.

> **Honest status.** By default ServiceSphere's embeddings come from `local:hash-concepts-v1`, a **hashing embedder, not a neural model**. pgvector is **optional**: without it, vectors are stored as `real[]` and searched in Go. Without an LLM key, answers are **extractive**: real sentences copied from the documents, with citations.

## How ServiceSphere does it

```mermaid
flowchart LR
    subgraph Ingest["Ingest (startup sync + admin edits)"]
        MD["knowledge/docs/*.md<br/>(front matter: title, visibility)"] --> CH["ChunkMarkdown<br/>≤350 tokens, 60 overlap,<br/>never crosses a heading"]
        CH --> DC[(document_chunks<br/>+ generated tsvector)]
        CH --> EM["Embed chunks"] --> EV[(embeddings)]
    end
    subgraph Ask["Ask"]
        Q[Question] --> VIS["VisibleTo(role)"]
        VIS --> KW["Keyword: tsquery on chunks"]
        VIS --> VS["Vector: nearest chunks<br/>among allowed IDs"]
        KW --> RRF["Reciprocal Rank Fusion k=60"]
        VS --> RRF
        RRF --> GATE{"Coverage gate"}
        GATE -->|too weak| NF["'I couldn't find this… I won't guess'"]
        GATE -->|ok, LLM on| LLM["LLM answer JSON<br/>+ citation validation"]
        GATE -->|ok, no LLM| EX["Extractive answer<br/>top 3 sentences [n]"]
        LLM -->|invalid| EX
    end
```

### 1. The documents

`knowledge/docs/` contains eight Markdown files: `account-and-privacy`, `admin-operations`, `ai-assistant-faq`, `cancellation-refund-policy`, `how-booking-works`, `payments-and-fees`, `provider-handbook` and `trust-and-safety`. Each starts with front matter:

```
---
title: Cancellation & refund policy
visibility: public   # public | customer | provider | admin
---
```

They are embedded into the binary (`knowledge/embed.go`). At start-up, `SyncBuiltins` syncs them into `knowledge_documents` under a `builtin:` source prefix and removes stale ones. Admins can add their own documents through the admin API, but built-in documents are read-only (`Forbidden`).

### 2. Chunking

`internal/ai/rag/chunk.go`:

- `MaxChunkTokens = 350`, `OverlapTokens = 60`.
- `ChunkMarkdown` "splits a Markdown document into chunks that never cross a heading boundary. Long sections are split on paragraph boundaries (and very long paragraphs on sentence boundaries) with a small overlap."
- It ignores `#` lines inside code fences (they are not headings).
- Each chunk keeps its **heading path** joined with " › ", for example `Cancellation & refund policy › Customer cancellations`. The heading is indexed with a higher weight and shown in citations.

Why these choices? Chunks that are too big dilute the match and waste the model's context window. Chunks that are too small lose meaning ("50%" without "less than 24 hours"). Respecting headings keeps each chunk about one topic, and the overlap keeps sentences that straddle a split findable.

### 3. Ingestion is incremental and atomic

`Service.Ingest` (`internal/ai/rag/rag.go`):

- skips unchanged documents (same `content_hash` and status `indexed`),
- in **one transaction**: upserts the document, deletes the old chunks and batch-inserts the new ones,
- then embeds the chunks. If embedding fails, the document is still marked indexed, with a note that it has "keyword retrieval only". Keyword search works without vectors.

The embedding store (`internal/ai/embedding/embedding.go`, `Store.Upsert`) also skips unchanged rows. It hashes `model + "\0" + text` and only re-embeds when the hash changes, in batches of 50. The `embeddings` table stores the **model name** with each vector. Vectors from different models are not comparable, so switching embedder means re-embedding (the hourly `embedding.backfill` job finds missing rows).

### 4. Embeddings, and the honest truth about the local one

An embedding maps text to a vector, here of `Dims = 768` numbers (ADR-012 uses 768 for every embedder so the table shape never changes). Texts with similar meaning should get vectors pointing in similar directions. **Cosine similarity** measures that. With unit-length vectors, cosine similarity is just the dot product.

ServiceSphere supports three embedders (`FromConfig`; `AI_EMBEDDING_PROVIDER=auto` prefers Gemini, then OpenAI, then local):

- `gemini-embedding-001` (Gemini), or
- `text-embedding-3-small` (OpenAI), which are neural models, or
- `local:hash-concepts-v1`, the default without keys.

The local embedder uses **feature hashing**. It extracts features from the text and hashes each one into one of 768 buckets:

```go
// Vector embeds one text. Feature weights: concept 3.0, implied category 1.5,
// token 1.0, token bigram 0.5, character trigram 0.25 (typo tolerance).
func (Local) Vector(text string) []float32 {
	feats := map[string]float64{}
	for _, c := range nlp.Concepts(text) {
		feats["c:"+c.ID] += 3
		...
	}
	...
	for f, w := range feats {
		h := fnv.New64a()
		_, _ = h.Write([]byte(f))
		sum := h.Sum64()
		idx := int(sum % Dims)
		sign := float32(1)
		if (sum>>63)&1 == 1 {
			sign = -1
		}
		...
		v[idx] += sign * float32(val)
	}
	return llm.Normalize(v)
}
```

What gives it *some* semantic power is the **concept lexicon** in `internal/ai/nlp/lexicon.go`. This is a hand-built English/Bangla list mapping phrases like "not cooling" or "overheating" to concepts and categories. So "laptop gets very hot" and "laptop overheating" share a concept feature even though they share few words. Character trigrams add typo tolerance.

What it **cannot** do: understand anything outside its lexicon, handle paraphrases it was not taught, or compete with a trained model on general text. It is fast, free, deterministic and offline, and that is all it claims to be. Because local similarities run on a different scale from neural ones, the code uses **different thresholds** for each, for example a similarity floor of 0.12 for local and 0.45 for neural in RAG.

### 5. Vector storage: pgvector or `real[]`

Chapter 04 showed the migration that tries `CREATE EXTENSION vector`. `NewStore` detects which column type exists and adapts:

- **With pgvector**: `embedding vector(768)` with **HNSW** indexes (an approximate nearest-neighbour graph) per entity type. The query uses the cosine-distance operator `<=>`:
  ```sql
  SELECT entity_id, 1 - (embedding <=> $1::vector) FROM embeddings
  WHERE entity_type = $2 AND model = $3 AND entity_id = ANY($5)
  ORDER BY embedding <=> $1::vector LIMIT $4
  ```
- **Without pgvector**: `real[]`. `SearchVector` loads the vectors for an entity type into memory (cached for 5 minutes) and computes dot products in Go. This is a brute-force exact search. It is fine for thousands of vectors, but not for millions.

### 6. Hybrid retrieval with Reciprocal Rank Fusion

`Service.Retrieve` runs two searches and fuses them:

1. **Keyword**: PostgreSQL full-text search on `document_chunks.tsv`, ranked by `ts_rank_cd`, top 20. A small Bangla→English gloss table (`expandQuery`) lets a Bangla question match English documents.
2. **Vector**: nearest chunks by embedding similarity, with a floor that rises to at least 60% of the best hit, so weak neighbours are dropped.

**Reciprocal Rank Fusion** adds `1/(k + rank)` for each list a chunk appears in, with `k = 60`:

```go
const rrfK = 60.0
...
fused[p.ChunkID] += 1 / (rrfK + float64(i+1))   // keyword list
...
fused[h.ID] += 1 / (rrfK + float64(rank))       // vector list
```

Why RRF? Keyword scores (`ts_rank_cd`) and cosine similarities are on different scales, so you cannot just add them. RRF uses only **ranks**, needs no tuning, and rewards chunks that both methods agree on.

**Access control happens before retrieval.** `VisibleTo(role)` gives `public` to everyone, adds `customer` for customers, `provider` for providers, and everything for admins. The keyword query filters `c.visibility = ANY($2)`. The vector search is restricted to the allowed chunk IDs: "Vector search is restricted to chunks the caller may see, so a private passage can never be retrieved, even as a near neighbour." The API test `TestKnowledgeAnswersAreCitedAndScopedByRole` asserts that an anonymous answer never cites `admin-operations` or `provider-handbook`.

### 7. Answering: gate, generate, validate

`Service.Ask`:

1. **Coverage gate.** `coverage` measures what share of the question's topical words appear in the retrieved passages. If it is below `minCoverage = 0.6`, and the top similarity is not "strong" (0.55 local / 0.72 neural), the answer is the not-found message: "I couldn't find this in ServiceSphere's help articles, so I won't guess." The comment gives the reason: "pay with bitcoin" must not be answered from the payments page just because it says "pay".
2. **LLM path** (if the `knowledge` feature is enabled). The model gets numbered passages and must return `{"answer": string, "found": boolean}`. The system prompt says: "Never use outside knowledge and never guess numbers, fees or time limits." Then the code checks: "every [n] must name a passage, and at least one must be present." An answer without valid citations is **rejected**, and the extractive path is used instead.
3. **Extractive baseline.** It picks the three sentences that best match the question's terms and attaches `[n]` citations. Nothing is generated, so nothing can be invented.

The response has `answer`, `found`, `citations` (title, heading, source, snippet) and `engine`. The `engine` label tells you who actually decided the answer:

- If the **gate** refuses, the reply is always `engine: "baseline"`, even when an LLM is configured, because no model was called. The code comment says: "The deterministic retrieval gate decided; no model was called, so the answer is labelled baseline even when an LLM is configured."
- If the gate passes and the **model** returns `found: false`, the not-found reply is labelled `engine: "llm"`, because a model really was called and made that decision.

An honest engine label matters for the AI usage numbers and for anyone debugging an answer.

### 8. The same ideas in service search

`internal/search/search.go` applies hybrid retrieval to service listings:

1. **Understand**: `nlp.Understand` pulls filters from the text ("AC not cooling in Mirpur under 2000 taka" → category, city, maximum price).
2. **Retrieve twice**: keyword (`ts_rank_cd` + `0.6 × similarity(title)` with trigrams) and semantic (embeddings), both inside the same filtered "universe" of publicly visible services. If an admin turns the `search` feature switch off, the semantic half is skipped. `meta.mode` becomes `"keyword"` and `meta.notice` says "Semantic matching is turned off; showing keyword matches."
3. **Fuse with RRF (k = 60)**, then blend in a quality prior: `score = 0.85 × relevance + 0.15 × (prior / 5)`. The prior is a **Bayesian average rating** that shrinks toward 4.0 with weight 5: `(avg × n + 4.0 × 5) / (n + 5)`. A provider with one 5-star review does not outrank one with two hundred 4.8-star reviews.
4. **Explain**: every result carries reasons computed from the actual match signals, "never invented by a model".

## Why this design over alternatives

- **Hybrid (keyword + vector) over vector-only:** exact terms like a booking reference (`SS-` plus six characters), a brand name or "24 hours" are matched reliably by keywords, while vectors catch paraphrases. RRF combines them without tuning weights.
- **PostgreSQL + pgvector over a separate vector database:** one system, transactional updates, and access-control filters in the same SQL. A dedicated vector database makes sense at a much larger scale.
- **A refusal path:** a "not found" answer is far better than a confident wrong refund policy.
- **Extractive fallback:** still useful, and can never hallucinate.

## Common mistakes

- **Filtering permissions *after* retrieval**, or worse, in the prompt. Private text has then already reached the model.
- **Chunking across headings**, which mixes topics in one chunk.
- **Comparing vectors from different embedding models.** ServiceSphere stores the model name with each vector for this reason.
- **Using one similarity threshold for all embedders.** Score distributions differ.
- **Trusting citations without checking them.** Models cite passages that do not exist.
- **Forgetting that ANN indexes are approximate**, and that adding a `WHERE` filter to an HNSW search can return fewer than `k` rows. Measure recall on your own data.

## Try it yourself

1. Ask `POST /api/v1/knowledge/ask` these three questions and compare `found`, `citations` and `engine`:
   - "How much refund if I cancel 10 hours before?"
   - "Can I pay with bitcoin?"
   - A Bangla question about refunds.
2. Run `SELECT heading, left(content, 80) FROM document_chunks ORDER BY document_id, chunk_index LIMIT 10;` and look at the heading paths.
3. Check whether you have pgvector: `SELECT format_type(atttypid, atttypmod) FROM pg_attribute WHERE attrelid = 'embeddings'::regclass AND attname = 'embedding';`.
4. Read `TestChunkMarkdownRespectsHeadingsAndSize` in `internal/ai/rag/rag_test.go`, then add a case with a heading inside a code fence.
5. Search for a service with a typo ("AC repiar") and read the `reasons` on the results.

## Self-check questions

1. What are the three steps of RAG, and what does ServiceSphere do when retrieval is too weak?
2. Why does RRF use ranks instead of raw scores?
3. How does ServiceSphere guarantee that a customer never receives an admin-only passage?
4. What is a hashing embedder, and what can't it do compared with a neural embedding model?
5. Why is a Bayesian average rating better than a plain average for ranking?
