# Architecture Decision Records

Each record: context → decision → consequences. Newest decisions are appended at the end.

---

## ADR-001 Modular monolith instead of microservices
**Context.** Booking, payment and notification must stay consistent; one developer maintains the system; the project is also a learning vehicle.
**Decision.** One Go module, one deployable binary, package-per-feature boundaries, asynchronous work through a Postgres outbox + job queue.
**Consequences.** Simple deploys, real ACID transactions across modules, easy local debugging. Scaling is vertical plus "run more workers". If a module ever needs independent scaling, its interface + event contracts are the seam to extract it.

## ADR-002 Package-by-feature layout
**Context.** The reference layout in the brief mixes layer folders (`handler/`, `service/`, `repository/`) with domain folders. Layer folders scatter one feature across many packages and encourage import cycles.
**Decision.** Each domain package (`booking`, `payment`, …) holds everything for that feature: its HTTP handler, its service logic and its SQL. Small modules keep it in one or two files (for example `catalog.go` + `handler.go`); larger ones split further (`booking/` has `service.go`, `slots.go`, `statemachine.go`, `handler.go`). There is no separate repository layer: services run SQL through pgx directly. Shared infrastructure lives in `internal/platform/*`.
**Consequences.** A feature can be read top-to-bottom in one folder. Cross-module calls go through small interfaces declared by the consumer.

## ADR-003 chi + net/http, no web framework
**Decision.** `go-chi/chi/v5` for routing and middleware composition; everything else is the standard library (`net/http`, `log/slog`, `encoding/json`).
**Consequences.** Handlers are plain `http.HandlerFunc`; knowledge transfers to any Go codebase.

## ADR-004 pgx v5 with hand-written SQL (no ORM)
**Context.** Learning goal is relational modelling and SQL; queries need Postgres features (exclusion constraints, `FOR UPDATE SKIP LOCKED`, full-text, pgvector).
**Decision.** `jackc/pgx/v5` + `pgxpool`; repositories hold SQL strings; `pgx.CollectRows` maps rows.
**Consequences.** More boilerplate than an ORM, but every query is visible and tunable. A small `database.WithTx` helper standardises transactions.

## ADR-005 Embedded SQL migrations with a tiny in-house migrator
**Context.** Options: golang-migrate, goose, atlas, or ~120 lines of code.
**Decision.** Numbered `migrations/NNNN_name.up.sql` files embedded with `embed.FS`, applied in order inside transactions, recorded in `schema_migrations`, guarded by a Postgres advisory lock so concurrent replicas cannot race.
**Consequences.** No extra CLI to install; the mechanism is fully explainable in the learning guide. Down migrations are intentionally not supported in production (forward-only fixes); documented.

## ADR-006 Double-booking prevention in the database
**Decision.** Exclusion constraint on `(provider_id, tstzrange(starts_at, ends_at))` for active statuses (requires `btree_gist`), plus provider-row `FOR UPDATE` in the booking transaction.
**Consequences.** Correct even with multiple API replicas and bugs in application code. Requires mapping SQLSTATE 23P01 to HTTP 409. Concurrency test fires N parallel requests for one slot and asserts exactly one success.

## ADR-007 Authentication: short-lived JWT access token + rotating opaque refresh token
**Decision.** Access token: HS256 JWT, 15 minutes, carries `sub`, `role`, `sid`. Refresh token: 256-bit random value, only its SHA-256 hash stored, rotated on every use, grouped in a *family*; presenting an already-rotated token revokes the whole family (theft detection). Browser clients use HttpOnly cookies (`SameSite=Lax` access, `SameSite=Strict` + narrow path for refresh) plus a double-submit CSRF token; API clients may send `Authorization: Bearer`.
**Consequences.** Access tokens are stateless and fast; revocation latency ≤ 15 minutes for access tokens, immediate for refresh. Each request also checks the session is not revoked via a cached lookup (Redis, 60 s) — trading one cache read for faster logout.

## ADR-008 Argon2id for password hashing
**Decision.** Argon2id (m=64 MiB, t=1, p=4 in production; reduced in tests) encoded as a PHC string so parameters can be upgraded and old hashes re-hashed on next login.

## ADR-009 PostgreSQL as job queue; Redis for cache, rate limits and pub/sub
**Context.** Jobs created by business transactions must not be lost if Redis is down or if the process crashes between commit and enqueue.
**Decision.** `jobs` table with `FOR UPDATE SKIP LOCKED` claiming, exponential backoff, `dead` status after max attempts, admin retry. Redis is optional: cache-aside reads, fixed-window rate limits, notification fan-out (pub/sub) for live streams. Without Redis the app falls back to in-memory implementations (single instance only, documented).
**Consequences.** Exactly one source of truth; queue throughput is lower than a dedicated broker but far above this product's needs.

## ADR-010 Transactional outbox for domain events
**Decision.** Services write `outbox_events` in the same transaction as the business change. A dispatcher converts each event into one job per subscribed handler; the job's `dedupe_key` is `evt:<event id>:<job kind>` (unique), so a re-dispatched event never creates a second job.
**Consequences.** At-least-once delivery; handlers must be idempotent (e.g., notifications use a dedupe key).

## ADR-011 AI provider abstraction with deterministic baselines
**Context.** No API keys exist in the development environment; the brief requires all 12 AI features and forbids fake functionality.
**Decision.** `llm.Client` interface with Gemini and OpenAI adapters (plain `net/http`, no SDK), a router that applies quotas/timeouts/fallback and logs usage, and a **baseline** implementation for each feature built from deterministic NLP (lexicons, rules, hashing embeddings, extractive QA, statistics). Every AI response is tagged with the engine that produced it.
**Consequences.** The full product is usable and testable offline; quality improves when keys are configured. The Gemini and OpenAI adapter wire formats (generation, tool calls, streaming, Gemini embeddings) are covered by contract tests against `httptest` servers (`internal/ai/llm/llm_test.go`); the OpenAI embedding call and the Stripe adapter have no such tests. Live-provider behaviour must be verified by the owner with real keys (documented in PROJECT_STATUS.md).

## ADR-012 Embedding dimension 768 for all embedders
**Decision.** Gemini `gemini-embedding-001` (output_dimensionality=768), OpenAI `text-embedding-3-small` (dimensions=768) and the local hashing embedder all emit 768-dim L2-normalised vectors. Each stored vector records its model; switching models triggers re-indexing jobs.

## ADR-013 pgvector with a portable fallback
**Context.** The Docker image `pgvector/pgvector:pg17` provides pgvector; some developer machines (including the one this project was built on) have PostgreSQL without the extension.
**Decision.** Migration creates the `vector` extension when available and uses `vector(768)` + HNSW index; otherwise it uses `real[]`. The Go vector store detects the column type at startup and switches between `ORDER BY embedding <=> $1` and an in-Go cosine scan (documented as development-only, O(n)).
**Consequences.** CI runs against real pgvector; local dev without Docker still works.

## ADR-014 Money as integer minor units, single currency (BDT)
**Decision.** `amount_cents BIGINT` (poisha), currency column fixed to `BDT` for now. No floats for money anywhere.

## ADR-015 Offset pagination with hard caps
**Decision.** `page` + `page_size` (max 100) and `meta.total` for admin tables; deterministic ordering with an id tiebreaker. Keyset pagination is documented as the upgrade path for large tables.

## ADR-016 Frontend talks to the API through a same-origin rewrite
**Decision.** Next.js rewrites `/api/*` to the Go API so cookies are first-party, CORS is unnecessary for the browser app, and `SameSite` cookies work. CORS remains configurable for third-party API clients.

## ADR-017 Payment gateway abstraction with a local sandbox
**Decision.** `payment.Gateway` interface (`CreateCheckout`, `Refund`, `FetchStatus`, `ParseWebhook`, which verifies the signature and decodes the event). Implementations: `sandbox` (in-repo simulated PSP: hosted checkout page + HMAC-signed webhooks delivered through the real webhook endpoint) and `stripe` (Checkout Sessions + `Stripe-Signature` verification). Card data never touches ServiceSphere.

## ADR-018 Human-in-the-loop for sensitive AI actions
**Decision.** Tools that change state (`create_booking`, `cancel_booking`) never execute directly from a model call. They create an `ai_pending_actions` row containing validated arguments; the user confirms in the UI, which calls an authenticated endpoint that runs the normal service method.

## ADR-019 Deterministic baseline dialogue manager for the assistant
**Context.** No model key is guaranteed (none exists in development or CI), yet the assistant must search, check availability and prepare bookings in English and Bangla.
**Decision.** The assistant has two engines behind one tool layer: an LLM agent (function calling through `internal/ai/agent`) and a rule-based dialogue manager (`internal/ai/assistant/engine.go`) that uses the same capabilities (`tools.go`) and stores conversation state (last services, slots, date, goal). The LLM is used when configured and within budget; any failure falls back to the baseline. Every reply is tagged `engine`.
**Consequences.** The product works and is testable offline; behaviour is predictable. The baseline understands a fixed set of intents only — it is not a general conversational model, and the docs say so.

## ADR-020 Slot cards and ordinal references come from the same list
**Context.** "Book the 2nd one" booked a different time than the second slot shown, because the text listed the nearest times while state held the whole day.
**Decision.** `turn.slotsCard` both renders the slots card and stores the exact list in conversation state; every path that shows slots goes through it.
**Consequences.** Ordinals always refer to what the customer sees. Regression covered by the API smoke and `TestAssistantBookingNeedsConfirmation`.

## ADR-021 RAG: hybrid retrieval with a coverage gate, extractive fallback
**Decision.** Knowledge documents (built-ins embedded from `knowledge/docs`, plus admin-authored) are chunked by heading, retrieved by full-text OR prefix query plus vector similarity restricted to chunks the caller's role may see, and fused with RRF. If the question's content terms are not covered (`minCoverage = 0.6`, with a strong-similarity override), the answer is "not found" instead of a guess. The LLM path must cite retrieved chunks (citations are validated); the baseline returns the best cited sentences.
**Consequences.** No invented policy answers; access control is enforced in SQL, not in the prompt. Answers from the baseline are extractive, so they read less fluently.

## ADR-022 Grounding checks on generated business text
**Decision.** Provider BI answers from the LLM are accepted only if every multi-digit number appears in the computed facts; generated service descriptions are scrubbed of sentences that claim qualifications, guarantees, awards or numbers not present in the provider's input, and the provider is warned.
**Consequences.** Cheap, deterministic protection against the most damaging hallucinations (made-up revenue figures, fake certifications). It can reject a correct paraphrase; the fallback is the deterministic text.

## ADR-023 Fraud detection is explainable rules plus human review
**Decision.** Rules (review bursts, shared-IP reviews, cancellation abuse, payment-failure bursts, refund-rate outliers by z-score, rating/sentiment mismatch, booking velocity) produce scored flags with evidence. Admins dismiss or confirm with a mandatory note; a dismissed subject is not re-flagged on equal evidence for 14 days. Flags never suspend accounts.
**Consequences.** Every flag can be explained to the person affected; no automated punishment. Rules miss novel patterns — a learned model would need labelled data the project does not have.

## ADR-024 Forecasts are statistical, evaluated against a naive baseline
**Decision.** Weekly demand uses damped Holt exponential smoothing (`internal/analytics/forecast.go`) and reports a hold-out backtest: the last weeks are held out and Holt's WAPE is compared with a 4-week moving average (`baseline: "moving_average_4"`), including `beats_baseline: false` when it does not win. Booking cancellation risk uses a small logistic regression trained daily on a time-ordered 80/20 split, reporting hold-out AUC next to a baseline AUC; with too little data the heuristic is used and labelled as such. Predicted values are a separate series from actuals in every API response.
**Consequences.** Honest numbers on small data; the UI can say "not better than a moving average yet" instead of implying accuracy.

## ADR-025 OpenAPI generated from the router and Go types
**Decision.** `internal/server/openapi_test.go` walks the chi router, maps every route to a catalogue entry with real request/response Go types, and generates `api/openapi.yaml` and the Postman collection by reflection. The test fails on undocumented routes, stale entries or a stale file.
**Consequences.** The contract cannot silently drift. Inline request shapes for anonymous handler structs are still written by hand in the catalogue and must be kept in sync when a handler changes.

## ADR-026 Webhooks: verify, deduplicate, acknowledge permanent failures
**Decision.** Webhooks are HMAC-verified with a 5-minute tolerance, stored in `webhook_events` keyed by event id, applied in a transaction that is idempotent per payment. A correctly signed event that can never be applied (unknown session) is recorded with its error and acknowledged with 200 so the PSP stops retrying; transient errors return 5xx so it retries.
**Consequences.** No retry storms; anomalies remain visible in `webhook_events` and to reconciliation.
