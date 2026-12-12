# 20 — Glossary

These are the terms used in this guide, in alphabetical order. Where a term has a concrete home in ServiceSphere, the file or table is named. The chapter number in brackets is where the term is explained in depth.

---

**ACID**: Atomicity, Consistency, Isolation, Durability: the guarantees of a database transaction. [05]

**Actor**: In the booking state machine, *who* performs a transition: `customer`, `provider`, `admin` or `system` (`internal/booking/statemachine.go`). [07]

**Advisory lock**: A PostgreSQL lock on an arbitrary number rather than a row. The migrator uses `pg_advisory_lock` so only one instance migrates at a time. [04]

**Agent**: A loop that calls an LLM, executes the tools it asks for, and feeds the results back until it answers (`internal/ai/agent`). [12]

**ANN (approximate nearest neighbour)**: Fast vector search that trades a little accuracy for speed, for example HNSW. [11]

**apperr**: ServiceSphere's error vocabulary: errors carry a *kind* that maps to an HTTP status (`internal/platform/apperr`). [02, 03]

**Argon2id**: A memory-hard password-hashing algorithm, the current OWASP recommendation (`internal/auth/password.go`). [06]

**At-least-once delivery**: A message or job may be processed more than once, never zero times. Handlers must therefore be idempotent. [09]

**Audit log**: An append-only record of who did what, when and from where (`audit_logs`, `internal/audit`). [06]

**AUC (area under the ROC curve)**: The probability that a model scores a random positive above a random negative. 0.5 means no skill. [13]

**Backoff (exponential, with jitter)**: Waiting longer after each failed retry (2s, 4s, 8s...), randomised so that clients don't retry in sync (`jobs.Backoff`). [09]

**Backtest**: Evaluating a forecasting model on past data it was not fitted on. [13]

**Baseline (AI)**: The deterministic, non-LLM implementation of an AI feature. Responses are tagged `"engine": "baseline"`. [10]

**Basis points (bps)**: Hundredths of a percent. `PLATFORM_FEE_BPS=1000` means 10%. [07]

**Bayesian average**: A rating shrunk toward a prior, `(avg·n + 4.0·5)/(n + 5)` in search, so items with few reviews are not over-ranked. [11]

**Bearer token**: An access token sent in the `Authorization: Bearer ...` header instead of a cookie. [06]

**btree_gist**: A PostgreSQL extension that lets GiST indexes compare ordinary types such as `uuid` with `=`. It is needed for the booking exclusion constraint. [04]

**Build context**: The files sent to Docker when building an image. `.dockerignore` keeps secrets and unrelated folders out of it. [15]

**Cache-aside (lazy loading)**: Read from the cache; on a miss, load from the database and store the result (`cache.GetJSON`). [08]

**Caddy**: The web server in front of the production stack. It obtains HTTPS certificates automatically and routes `/api/*` to Go and everything else to Next.js (`deploy/Caddyfile`). [16]

**Cardinality (metrics labels)**: The number of distinct label values. High cardinality (user IDs as labels) breaks metric systems. [19]

**chi**: A lightweight Go HTTP router compatible with `net/http` (ADR-003). [03]

**Chunking**: Splitting documents into passages for retrieval (`rag.ChunkMarkdown`). [11]

**citext**: A PostgreSQL case-insensitive text type, used for emails. [04]

**Citation validation**: Checking that every `[n]` in an LLM answer refers to a real retrieved passage. [11]

**Cold start**: Recommending to a user with no history. [13]

**Collaborative filtering (item-item)**: "Customers who booked X also booked Y." [13]

**Composition root**: The single place where all dependencies are constructed and wired (`internal/app`). [01]

**Connection pool**: Reusable open database connections (`pgxpool`). [04]

**Content-based filtering**: Recommending items similar to those the user liked, using embeddings. [13]

**Context (`context.Context`)**: Go's carrier for cancellation, deadlines and request-scoped values. [02]

**Continuous integration (CI)**: Building and testing every push automatically (`.github/workflows/ci.yml`). [15]

**Contract test**: A test that checks your client against a fake of an external API's wire format (`internal/ai/llm/llm_test.go`). [10, 14]

**CORS (Cross-Origin Resource Sharing)**: Browser rules for cross-origin requests. The server allow-lists origins (`middleware.CORS`). [03]

**Cosine similarity**: The angle-based similarity of two vectors. For unit vectors it equals the dot product. [11]

**Coverage gate**: The RAG rule that refuses to answer when the passages do not contain enough of the question's key terms (`minCoverage = 0.6`). [11]

**CSP (Content-Security-Policy)**: A response header restricting what a page may load or execute. [03, 06]

**CSRF (Cross-Site Request Forgery)**: Tricking a browser into sending an authenticated request. Prevented here with a double-submit token. [06]

**Dead letter**: The final state of a job that failed permanently or ran out of attempts (`jobs.status = 'dead'`). [09]

**Dedupe key**: A unique key that makes an insert idempotent (jobs, notifications, emails, periodic jobs). [09]

**Dependabot**: A GitHub service that opens pull requests to update dependencies (`.github/dependabot.yml`). [15]

**Dependency injection (manual)**: Passing dependencies in through constructors instead of creating them inside. [01]

**Dialogue manager**: The baseline assistant's rule-based conversation logic (`assistant/engine.go`). [12]

**Distroless image**: A container image with no shell or package manager, only the app and its runtime needs. [15]

**Docker Compose**: A tool that starts several containers from one YAML file (`docker-compose.yml`, `deploy/docker-compose.prod.yml`). [15, 16]

**Double-submit cookie**: A CSRF defence in which a cookie value must be echoed in a header. [06]

**Dual-write problem**: Writing to two systems (a database and a queue or email) where a crash in between leaves them inconsistent. [09]

**Embedding**: A vector of numbers representing a text's meaning (768 dimensions here). [11]

**`embed` (Go)**: Compiling files into the binary with `//go:embed` (migrations, knowledge docs). [02]

**Engine tag**: The `"engine": "llm" | "baseline"` field on every AI response. [10]

**Envelope (JSON)**: The consistent response shapes: `{"data": ...}` or `{"error": {...}}`. [03]

**Eval suite**: Labelled test cases with thresholds for the AI features (`internal/ai/eval`, `cmd/aieval`). These are hand-written regression guards, not benchmarks. [10]

**Exclusion constraint**: A PostgreSQL constraint forbidding rows that "conflict" under given operators, for example overlapping time ranges for the same provider (`bookings_no_overlap`). [04, 05]

**EXIF (image metadata)**: Data stored inside photos, such as GPS position, camera serial and capture time. ServiceSphere strips it from uploaded images (`internal/platform/storage/strip.go`). [06]

**Explainability**: Showing *why* a result was produced (search reasons, recommendation reasons, model contributions, fraud evidence). [11, 13]

**Extractive answer**: An answer assembled from sentences copied verbatim from the source documents. [11]

**Fail open / fail closed**: On a dependency failure, allow the request (open) or reject it (closed). The rate limiter fails open. [08]

**Feature hashing**: Mapping features to vector positions with a hash function. This is how `local:hash-concepts-v1` works. [11]

**Feature switch (AI)**: An admin toggle per AI feature (`ai_settings`). LLM features check it through `Enabled`; `search` and `recommendations`, which have no LLM path, read it through `FeatureOn`. [10, 13]

**Fixed window**: A rate-limit algorithm counting requests per fixed time bucket. [08]

**`FOR UPDATE`**: A SQL row lock held until the transaction ends. [05]

**Front matter**: The metadata block at the top of a Markdown file (`title`, `visibility`). [11]

**Full-text search (FTS)**: PostgreSQL `tsvector`/`tsquery` search with ranking (`ts_rank_cd`). [04, 11]

**Generated column**: A column computed by PostgreSQL from other columns, such as `services.search_tsv`. [04]

**GIN index**: A PostgreSQL index type for composite values, used for `tsvector` and trigram search. [04]

**GiST index**: A PostgreSQL index type for ranges and geometric data, used by the exclusion constraint. [04]

**govulncheck**: Go's vulnerability scanner. It reports known vulnerabilities only in code your program actually calls. Run in CI. [15]

**Graceful shutdown**: Stop accepting work, finish in-flight work, then exit. [02]

**Grounding check**: Rejecting model output whose facts (numbers, quotes) do not appear in the source data. [10]

**Guardrail**: A safety check that must always pass (the `guardrails` eval suite requires 100%). [10]

**Hallucination**: A model stating something plausible but false. [10, 11]

**Health check (liveness/readiness)**: `/healthz` checks that the process is alive. `/readyz` checks that its dependencies are reachable. [03, 16]

**HMAC**: A keyed hash used to sign webhooks (`payment.Sign`, `VerifySignature`). [06]

**HNSW**: A graph-based approximate nearest-neighbour index used by pgvector. [11]

**Holt's method (damped trend)**: Exponential smoothing with level and trend, where the trend fades over the horizon. [13]

**HSTS**: The `Strict-Transport-Security` header that forces HTTPS. It is sent in production. [03]

**HttpOnly cookie**: A cookie JavaScript cannot read. It protects tokens from XSS. [06]

**Human-in-the-loop**: Requiring a person to confirm an AI-proposed action (ADR-018, `ai_pending_actions`). [12]

**IDOR (Insecure Direct Object Reference)**: Accessing another user's resource by changing an ID. It is prevented by ownership checks. [06]

**Idempotency**: Repeating an operation has the same effect as doing it once. [05, 09]

**Idempotency key**: A client-chosen key that lets the server replay a stored response for a retried request (`Idempotency-Key` header). [05]

**Integration test**: A test that uses real infrastructure, here a real PostgreSQL per test (`testutil.NewDB`). [14]

**Isolation level**: How much concurrent transactions see of each other. PostgreSQL defaults to READ COMMITTED. [05]

**Jitter**: Randomness added to retry delays. [09]

**JSON Schema**: A vocabulary for describing JSON shapes. It is used to validate tool arguments (`agent.ValidateArgs`). [12]

**JWT (JSON Web Token)**: A signed token carrying claims. The access token here is an HS256 JWT. [06]

**Keyset pagination**: Paging by "rows after this key" instead of by offset. [19]

**L2 regularisation**: A penalty on large model weights to reduce overfitting. [13]

**Lexicon**: A hand-built word list with meanings or weights (the concept lexicon, the sentiment lexicon). [11, 13]

**Link-time variable (`-ldflags -X`)**: Setting a Go string variable while linking, used to stamp `ops.Version` into the binaries. [15]

**LLM (large language model)**: A model that generates text, such as Gemini or OpenAI GPT models. [10]

**LLM router**: ServiceSphere's single gateway to models, enforcing switches, quotas, budget, timeouts, retries, fallback and logging (`llm.Router`). [10]

**Logistic regression**: A linear model producing a probability via the sigmoid function. [13]

**Lua script (Redis)**: Server-side code that Redis executes atomically. [08]

**Middleware**: A wrapper around an HTTP handler that runs code before and after it. [03]

**Migration**: A versioned schema change file (`migrations/000N_*.up.sql`). [04]

**Min-max normalisation**: Rescaling values to the range 0..1. [13]

**Modular monolith**: One deployable application with strong internal module boundaries (ADR-001). [01]

**MRR (mean reciprocal rank)**: The average of 1/rank of the first relevant result. [10]

**Multi-stage build**: A Dockerfile that compiles in one image and copies only the result into a small runtime image. [15]

**Outbox (transactional outbox)**: Writing events to a table in the same transaction as the business change, then dispatching them asynchronously (`outbox_events`). [09]

**Outbox lag**: How long the oldest undispatched outbox event has been waiting (`outbox_lag_seconds` in `/admin/system`). A growing lag means the worker is down or stuck. [09, 16]

**Ownership check**: Verifying that the caller owns or participates in a resource, not just that they have the right role. [06]

**Partial index / partial constraint**: An index or constraint with a `WHERE` clause that only covers some rows. [04]

**Pending action**: An AI-proposed state change waiting for human confirmation (`ai_pending_actions`, 15-minute TTL). [12]

**pgvector**: A PostgreSQL extension adding a `vector` type and nearest-neighbour indexes. It is optional here. [04, 11]

**pgx**: The Go PostgreSQL driver used by ServiceSphere (v5). [04]

**PHC string**: The self-describing password-hash format `$argon2id$v=19$m=...,t=...,p=...$salt$hash`. [06]

**Poisha**: 1/100 of a Bangladeshi taka. All `*_cents` columns are in poisha. [04, 07]

**Principal**: The authenticated identity attached to a request: user ID, role and session ID (`auth.Principal`). [06]

**Prompt injection**: Text that tries to override a model's instructions, either directly from the user or indirectly via retrieved data. [10, 12]

**PSP (payment service provider)**: An external payment processor. The in-repo *sandbox* simulates one. [07]

**Pub/sub**: Publish/subscribe messaging. It is used to push notifications to SSE streams (`pubsub.Broker`). [08]

**Quota (AI)**: Per-user daily limits on LLM requests and tokens, enforced from `ai_usage_logs`. [10]

**RAG (retrieval-augmented generation)**: Answering from retrieved documents rather than model memory. [11]

**Race condition**: A bug whose outcome depends on the timing of concurrent operations. [05]

**Race detector**: Go's `-race` flag, which detects unsynchronised memory access at run time. [14]

**Rate limiting**: Capping requests per key per time period. [08]

**RBAC (role-based access control)**: Permissions by role (`auth.RequireRole`). [06]

**Reaper**: The job-queue loop that requeues jobs stuck in `running` after a crash. [09]

**Reconciliation**: Periodically asking an external system for the truth, to repair missed events (`payment.reconcile`). [07]

**Refresh token rotation / reuse detection**: Issuing a new refresh token on every use, and revoking the session if an old one is presented again. [06]

**Regression guard**: Tests that catch behaviour getting worse, without claiming absolute quality. [10]

**Retention job**: Periodic deletion of old operational data (`maintenance.retention`). [09]

**Reverse proxy**: A server that receives client requests and forwards them to internal services (Caddy in production). [16]

**RRF (Reciprocal Rank Fusion)**: Combining ranked lists by summing `1/(k + rank)`, with k = 60 here. [11]

**SameSite**: A cookie attribute limiting cross-site sending (`Lax`, `Strict`). [06]

**Scheduler**: The component that enqueues periodic jobs with time-bucket dedupe keys (`jobs.Scheduler`). [09]

**Session**: A server-side record of a login (`auth_sessions`), revocable at any time. [06]

**SKIP LOCKED**: A SQL option to skip rows locked by others. It is the basis of the job queue. [05, 09]

**Slot engine**: The pure Go code computing bookable start times (`booking.Schedule.Slots`). [07]

**slog**: Go's structured logging package (`log/slog`). [02]

**Slowloris**: An attack that holds connections open by sending headers very slowly. `ReadHeaderTimeout` defends against it. [02]

**Snapshot (data)**: Copying values such as price and title onto a booking so later edits don't change history. [07]

**Soft delete**: Marking a row deleted (`deleted_at`) instead of removing it. [04]

**SQLSTATE**: PostgreSQL's error codes, for example `23505` (unique violation) and `23P01` (exclusion violation). [04]

**SSE (Server-Sent Events)**: A one-way server-to-browser stream over HTTP (`text/event-stream`). [03]

**Standardisation**: Rescaling a feature to mean 0 and standard deviation 1. [13]

**State machine**: Allowed transitions between statuses, with rules about who may perform each. [07]

**Streaming (LLM)**: Receiving model output incrementally. [10]

**System prompt**: The instructions given to a model before the conversation. [10, 12]

**Table-driven test**: A test that loops over a slice of cases. [14]

**Temperature**: A model's sampling randomness. [10]

**Thundering herd / cache stampede**: Many clients doing the same expensive work at once (cache expiry, synchronised retries). [08, 09]

**Time bucket**: A fixed time interval used in keys (rate-limit windows, periodic-job dedupe). [08, 09]

**Token (LLM)**: A unit of text for model input and output and for billing. [10]

**Token bucket**: A rate-limit algorithm with a refilling budget of tokens. [08, 19]

**Tool calling**: A model requesting that your code run a named function with arguments. [12]

**Transaction**: A group of statements that commit or roll back together (`database.WithTx`). [05]

**Trigram (`pg_trgm`)**: Three-character substrings used for fuzzy matching and typo tolerance. [04, 11]

**`tstzrange`**: The PostgreSQL range type over `timestamptz`. `'[)'` means start inclusive, end exclusive. [04]

**TTL (time to live)**: How long a cached value or token remains valid. [08]

**Unit test**: A fast test of logic with no external dependencies. [14]

**UUID**: A 128-bit identifier used as the primary key on most tables. [04]

**Visibility (knowledge base)**: Who may read a document: `public`, `customer`, `provider` or `admin` (`rag.VisibleTo`). [11]

**WAPE (weighted absolute percentage error)**: `Σ|error| / Σ|actual|`, a forecast error metric robust to zero values. [13]

**Webhook**: An HTTP callback from an external system, such as a payment provider. [06, 07]

**Worker**: A goroutine or process that executes background jobs (`cmd/worker`, `jobs.Queue`). [09]

**XSS (cross-site scripting)**: Injecting script into a page. HttpOnly cookies and CSP limit the damage. [06]
