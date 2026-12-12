# 18 — Backend Interview Preparation

Interviewers love a candidate who can say "in my project, we did X because Y, and the trade-off was Z". This chapter gives realistic interview questions with model answers **grounded in ServiceSphere**. Don't memorise them. Make sure you can explain each one with the code open, and then without it.

How to use this chapter:

1. Read the question and answer it out loud *before* reading the model answer.
2. Compare. Did you mention the trade-off? The failure case? A file you could show?
3. Practise drawing the diagrams from chapters 01, 05, 09 and 17 on a whiteboard.

---

## A. Go and service fundamentals

**Q1. How do you shut down a Go HTTP server gracefully?**

> Catch SIGINT/SIGTERM with `signal.NotifyContext`. When it fires, call `srv.Shutdown(ctx)` with a timeout. That stops accepting new connections and waits for in-flight requests. Then cancel the workers' context and wait on a `WaitGroup`, bounded by the same timeout. In ServiceSphere that is `cmd/api/main.go`: `SHUTDOWN_TIMEOUT` defaults to 20 s, and if the workers don't finish in time it logs "workers did not stop before timeout". Background jobs run on `context.WithoutCancel` with their own timeout, so an in-flight job completes instead of being killed half-way.

**Q2. Why pass `context.Context` everywhere?**

> For cancellation, deadlines and request-scoped values. If a client disconnects, the request context is cancelled and pgx abandons the query. The readiness check sets a 2-second deadline on its DB ping. The request ID travels in the context into logs and audit rows. The rule is: first parameter, never stored in a struct, never `context.Background()` deep inside a request.

**Q3. How do you structure errors so the HTTP layer can map them?**

> Services return typed errors with a *kind*: `apperr.Conflict("slot_unavailable", "...")`. One function, `httpx.StatusFor`, maps kinds to status codes: validation → 422, not found → 404, conflict → 409, and so on. Unknown errors become a 500 with a request ID, and the details are only logged. Services never import `net/http`, so the same `booking.Create` is used by the HTTP handler and by the AI assistant.

**Q4. When would you define an interface in Go?**

> At the consumer, when there is a real seam: two implementations, or a dependency that tests need to replace. Examples: `cache.Cache` (Redis or memory), `payment.Gateway` (sandbox or Stripe), `llm.Client` (Gemini or OpenAI). And `booking.Refunder`, which booking defines so it can call payment without an import cycle. `database.DBTX` lets one function run on either the pool or a transaction.

## B. API design

**Q5. Walk me through your middleware chain. Why does order matter?**

> Request ID → client IP → logger → panic recovery → security headers → CORS. Then for `/api/v1`: drain body → body limit → global rate limit → optional auth → CSRF. Then per route: require auth, require role, idempotency, extra rate limits. The order matters for several reasons. The logger has to wrap recovery to log the 500. Rate limiting runs before auth, so a flood of bad tokens is still throttled. CSRF needs to know whether auth cookies are present. Role checks need the principal that auth attached.

**Q6. How do you make `POST /bookings` safe to retry?**

> With an `Idempotency-Key` header. The middleware stores `(user_id, key)` with a hash of method, path and body using `INSERT ... ON CONFLICT DO NOTHING`. On a repeat: if the hash differs → 422 (key reused for another request); if the first is still running → 409; if it finished → replay the stored status and body with `Idempotent-Replayed: true`. A 5xx deletes the key so the client can retry for real. Keys expire after 2 days through the retention job.

**Q7. 403 or 404 when a user requests someone else's booking?**

> 404. A 403 confirms the resource exists, which leaks information (IDs, existence). ServiceSphere's services return `NotFound` when the caller is not a participant. 403 is used for role violations, such as a customer calling `/admin/...`, where existence is not a secret.

**Q8. How do you keep API docs in sync with code?**

> Generate them and test them. `internal/server/openapi_test.go` walks the live chi router and fails if any route is missing from the spec, or if the committed `api/openapi.yaml` is stale. Running it with `UPDATE_OPENAPI=1` regenerates the spec and a Postman collection from the real Go types.

## C. Databases and concurrency

**Q9. How do you prevent double booking?**

> Three layers. (1) In a transaction, lock the provider's row with `SELECT ... FOR UPDATE`, so concurrent bookings for that provider queue up. (2) Recompute the free slots inside the transaction and verify the requested start, which also enforces working hours, notice and the slot grid. (3) The final guard is a PostgreSQL exclusion constraint: `EXCLUDE USING gist (provider_id WITH =, tstzrange(starts_at, ends_at, '[)') WITH &&) WHERE (status IN (active statuses))`. A violation (`23P01`) maps to 409. An integration test fires 20 goroutines at one slot and asserts exactly 1 success and 19 conflicts.
>
> *Follow-up: why `[)`?* Half-open intervals, so 10:00–11:00 and 11:00–12:00 don't overlap.
> *Follow-up: why not SERIALIZABLE?* It works too, but you must retry serialization failures everywhere. The explicit lock plus constraint is simpler to reason about and test.

**Q10. What is `FOR UPDATE SKIP LOCKED` and where did you use it?**

> It locks rows like `FOR UPDATE` but skips rows already locked by others instead of waiting. It is the standard way to build a work queue on PostgreSQL. ServiceSphere uses it to claim jobs (`UPDATE jobs SET status='running' WHERE id = (SELECT ... FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING ...`) and in the outbox dispatcher. Many workers, no duplicates, no blocking.

**Q11. How do you run migrations safely when several instances start at once?**

> Take a PostgreSQL advisory lock (`pg_advisory_lock`) before migrating, so only one instance migrates and the others wait. Each migration file runs in its own transaction together with its `schema_migrations` row, which PostgreSQL's transactional DDL makes possible. Files are embedded in the binary and append-only.

**Q12. How do you store money?**

> As integer minor units (`bigint` poisha), never floats. Fees are in basis points: `price × bps / 10 000`. Refund percentages use integer maths. The booking stores a snapshot of price, fee and currency, so later price changes don't rewrite history.

**Q13. Explain a partial unique index with an example.**

> A unique index with a `WHERE` clause. "At most one *live* payment per booking": `CREATE UNIQUE INDEX ... ON payments (booking_id) WHERE status IN ('pending','succeeded','refunded','partially_refunded')`. Failed payments don't count, so the customer can try again. Similar ones: one open dispute per booking, one open fraud flag per subject and rule.

## D. Security

**Q14. Describe your authentication design.**

> A short-lived HS256 JWT access token (15 min) and an opaque refresh token (32 random bytes, 30 days), both in HttpOnly cookies. The refresh cookie is `SameSite=Strict` and scoped to `/api/v1/auth`. Only the SHA-256 of the refresh token is stored. Each refresh rotates it. Presenting an already-used token means theft or a replay, so the whole session is revoked and the event audited. To revoke access tokens early, the middleware checks that the session is active, with the answer cached for 60 s and deleted on revocation. Passwords are hashed with Argon2id (64 MiB) using PHC strings, with rehash-on-login.

**Q15. You use cookies. How do you stop CSRF?**

> Double-submit token: a readable `ss_csrf` cookie whose value must be echoed in the `X-CSRF-Token` header on every unsafe request that carries auth cookies, compared in constant time. An attacker's page can make the browser send cookies but cannot read them, so it cannot set the header. SameSite cookies add a second layer. Bearer-token clients skip it, because they don't use ambient cookies.

**Q16. How do you defend login against brute force and user enumeration?**

> IP rate limit on auth routes (30/min). Per-account lockout after 10 failures for 15 minutes. The same error message for an unknown email and a wrong password. A dummy Argon2 verification for unknown emails so the timing matches. "Forgot password" always returns success.

**Q17. How do you verify payment webhooks?**

> HMAC-SHA256 over `"<timestamp>.<body>"` with a shared secret, header `t=...,v1=...`, compared with `hmac.Equal`, rejected if the timestamp is more than 5 minutes off (replay protection). Then deduplicate on `(gateway, event_id)` and apply the outcome idempotently: the payment row is locked and nothing happens if it is no longer `pending`. A reconciliation job polls the gateway in case a webhook is lost.

## E. Async processing and caching

**Q18. What is the transactional outbox pattern and why did you need it?**

> Writing to the database *and* triggering a side effect (email, queue) is a dual write: a crash between them loses one. With the outbox, the event is a row inserted in the same transaction as the business change. A dispatcher later moves committed events into jobs, with dedupe keys (`evt:<id>:<kind>`). Consumers must be idempotent, because delivery is at-least-once. For example, notifications have `UNIQUE(user_id, dedupe_key)`.

**Q19. How do your retries work?**

> Exponential backoff with jitter: about 2^attempt seconds, capped at 10 minutes, ±20% random. Permanent errors (bad payload) are wrapped with `jobs.Permanent` and go straight to the dead-letter state. After `max_attempts` (default 5) the job is `dead` and visible in the admin jobs view with a retry button. A reaper requeues jobs stuck in `running` for more than 10 minutes (a crashed worker).

**Q20. Is your rate limiter accurate? What would you change at scale?**

> It is a fixed window: a Redis Lua script does `INCR` plus `PEXPIRE` atomically. It is cheap, but it allows up to 2× the limit around window edges. It fails open if Redis is down, which is a deliberate availability choice. For smoother limiting I'd use a sliding-window counter or a token bucket. Without Redis it falls back to an in-memory limiter that is per instance only. That's documented as a residual risk.

**Q21. How do you handle cache invalidation?**

> Cache-aside with TTLs. Delete the key on writes, for example the category list when categories or services change. A `:v1` suffix lets a release change the cached shape safely. For review insights, the key includes the review count and last-update time, so new data automatically means a new key. Cache errors never fail requests; we just load from the database.

## F. AI in production

**Q22. How do you integrate an LLM safely?**

> All calls go through one router that enforces feature switches, per-user daily quotas, a global daily budget, per-attempt timeouts, retries on 429/5xx only, provider fallback, and a usage log row with tokens and cost. There are no retries once streaming has started, to avoid duplicated text. Every feature has a deterministic baseline, so a provider outage or a spent budget degrades quality, not availability. Responses are labelled `engine: llm|baseline`.

**Q23. How do you stop an AI agent from doing something harmful?**

> The model can only request registered tools. Arguments are validated against a JSON schema that rejects unknown fields. Handlers take the user's identity from the session, never from model arguments. Hard limits: 5 steps, 3 calls per step, per-tool timeouts. Every call is audited. State-changing tools only create a *pending action* that expires in 15 minutes. The human confirms with their own request, the claim is atomic, and the booking service re-validates everything. A test proves the confirm fails if someone else took the slot in the meantime.

**Q24. How does your RAG avoid hallucinated answers?**

> Hybrid retrieval: full-text search plus vector search, fused with Reciprocal Rank Fusion. Visibility is filtered *before* retrieval by role. A coverage gate returns "I couldn't find this, so I won't guess" when the passages don't cover the question's key terms. The LLM must return JSON with `[n]` citations that refer to real passages, otherwise the answer is rejected and we fall back to an extractive answer of quoted sentences.

**Q25. How do you evaluate the AI features? Be honest about limits.**

> Eight suites with thresholds (intent accuracy, date parsing, guardrails at 100%, sentiment, triage, search hit@3, knowledge answers), run by `go run ./cmd/aieval` in CI and from the admin console. But the cases are small and hand-written by us, the same people who wrote the baselines. They are a regression guard, not a benchmark. I would not quote them as accuracy numbers to users. In development, without an API key, they measure the deterministic baselines, and the default embedder is a hashing embedder, not a neural model.

## G. Testing and operations

**Q26. How do you test code that depends on PostgreSQL?**

> Against a real PostgreSQL. `testutil.NewDB` creates a fresh database per test from `TEST_DATABASE_URL`, runs the migrations, and drops it afterwards with `DROP DATABASE ... WITH (FORCE)`. Without the variable, integration tests skip, so newcomers can still run `go test ./...`. API tests start the whole app behind `httptest` with a cookie-jar client that behaves like a browser, including CSRF.

**Q27. A user reports "it failed". How do you debug it?**

> Get the `request_id` from the error body and find the log line (method, path, status, duration). Then follow the state in the database: the business tables, `audit_logs`, `outbox_events` → `jobs` (status, attempts, `last_error`), and for AI `ai_usage_logs`, `ai_tool_calls` and `ai_pending_actions`. `/admin/system` shows pool stats, queue counts and outbox lag.

**Q28. What would you change to scale this to 100× traffic?**

> Good answers mention measurement first, then specifics:
> - Run multiple API instances **with Redis** (required for shared rate limits, session-cache invalidation and SSE fan-out).
> - Separate worker processes (already supported with `WORKERS_ENABLED=false` and `cmd/worker`).
> - Tune `DB_MAX_CONNS` and add a connection pooler.
> - Add read replicas for analytics queries.
> - Switch offset pagination to keyset pagination for deep pages.
> - Move uploads from local disk to object storage (listed as a residual risk in the threat model).
> - Consider a dedicated broker only if the PostgreSQL queue becomes a measured bottleneck.

## H. Behavioural questions with a technical core

**Q29. Tell me about a trade-off you made.**

> Example: modular monolith vs microservices (ADR-001). We kept one deployable and one database, which gave us transactions across booking, history, outbox and audit. We gave up independent scaling per module. We protect the boundaries with package-by-feature and interfaces, so a module could be extracted later.

**Q30. Tell me about something you would do differently.**

> Pick something real and honest. Some examples from this codebase:
> - The fixed-window limiter's edge bursts.
> - The in-memory fallbacks being single-instance only.
> - The hand-written eval set being too small to generalise from.
> - Documentation drifting from code. ServiceSphere fixed this for the API with a generated OpenAPI test, which fails when the spec is stale. The prose docs (architecture, ADRs, threat model) have no such test. They drifted and had to be corrected by hand, which is a good argument for checking doc claims automatically wherever possible.

---

## A 60-second project pitch

> "ServiceSphere is a service-booking marketplace: a Go modular monolith on PostgreSQL with a Next.js frontend. The core is deterministic. A slot engine plus an exclusion constraint makes double booking impossible, tested with 20 concurrent goroutines. A state machine with actor rules covers the booking lifecycle. A transactional outbox feeds a `SKIP LOCKED` job queue with retries and dead-lettering. Security is HttpOnly-cookie auth with rotating refresh tokens, reuse detection and CSRF. On top there are AI features behind a router with quotas, budget and fallbacks. Each has a deterministic baseline, and an assistant whose actions need human confirmation. Everything is covered by integration and API tests against real PostgreSQL."

## Self-check

1. Pick any three questions above and answer them on a whiteboard with a diagram.
2. For each answer, name the file you would open to prove it.
3. For Q9, Q18 and Q23, state the failure each design prevents in one sentence.
