# Architecture Decision Records

Each record: context → decision → consequences. Newest decisions are appended at the end.

---

## ADR-001 Modular monolith instead of microservices
**Context.** Booking, payment and notification must stay consistent; one developer maintains the system; the project is also a learning vehicle.
**Decision.** One Go module, one deployable binary, package-per-feature boundaries, asynchronous work through a Postgres outbox + job queue.
**Consequences.** Simple deploys, real ACID transactions across modules, easy local debugging. Scaling is vertical plus "run more workers". If a module ever needs independent scaling, its interface + event contracts are the seam to extract it.

## ADR-002 Package-by-feature layout
**Context.** The reference layout in the brief mixes layer folders (`handler/`, `service/`, `repository/`) with domain folders. Layer folders scatter one feature across many packages and encourage import cycles.
**Decision.** Each domain package (`booking`, `payment`, …) contains its own `handler.go`, `service.go`, `repository.go`, `model.go`. Shared infrastructure lives in `internal/platform/*`.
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
**Decision.** Services write `outbox_events` in the same transaction as the business change. A dispatcher converts each event into one job per subscribed handler with `UNIQUE(event_id, handler)`.
**Consequences.** At-least-once delivery; handlers must be idempotent (e.g., notifications use a dedupe key).

## ADR-011 AI provider abstraction with deterministic baselines
**Context.** No API keys exist in the development environment; the brief requires all 12 AI features and forbids fake functionality.
**Decision.** `llm.Client` interface with Gemini and OpenAI adapters (plain `net/http`, no SDK), a router that applies quotas/timeouts/fallback and logs usage, and a **baseline** implementation for each feature built from deterministic NLP (lexicons, rules, hashing embeddings, extractive QA, statistics). Every AI response is tagged with the engine that produced it.
**Consequences.** The full product is usable and testable offline; quality improves when keys are configured. Adapter wire formats are covered by contract tests against `httptest` servers; live-provider behaviour must be verified by the owner with real keys (documented in PROJECT_STATUS.md).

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
**Decision.** `payment.Gateway` interface (`CreateCheckout`, `Refund`, `FetchStatus`, `VerifyWebhook`). Implementations: `sandbox` (in-repo simulated PSP: hosted checkout page + HMAC-signed webhooks delivered through the real webhook endpoint) and `stripe` (Checkout Sessions + `Stripe-Signature` verification). Card data never touches ServiceSphere.

## ADR-018 Human-in-the-loop for sensitive AI actions
**Decision.** Tools that change state (`create_booking`, `cancel_booking`) never execute directly from a model call. They create an `ai_pending_actions` row containing validated arguments; the user confirms in the UI, which calls an authenticated endpoint that runs the normal service method.
