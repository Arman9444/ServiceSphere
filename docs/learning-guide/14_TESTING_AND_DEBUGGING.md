# 14 — Testing and Debugging

## What problem it solves

Tests let you change code without fear. Debugging skills let you find out *why* something broke in a system with many moving parts: HTTP, a database, background workers, caches and models.

The trap for beginners is to test only the easy parts (pure functions) and never the parts that actually break in production: SQL, concurrency, permissions and the glue between modules. ServiceSphere tests all of these, and this chapter shows how.

## How ServiceSphere does it

### 1. The kinds of tests in the repo

| Kind | What it checks | Examples | Needs a database? |
|---|---|---|---|
| **Pure unit tests** | Logic with no I/O | `booking/slots_test.go` (slots, state machine, refund policy), `ai/nlp/nlp_test.go`, `ai/agent/agent_test.go` (`TestValidateArgs`), `analytics/analytics_test.go`, chunking tests in `ai/rag/rag_test.go`, `ai/reviewai/reviewai_test.go` | No |
| **Contract tests** | Our HTTP adapters against fake providers | `ai/llm/llm_test.go`, which uses `httptest` servers that imitate Gemini and OpenAI | No |
| **Integration tests** | Real SQL, constraints, transactions | `booking/booking_integration_test.go`, `platform/database/migrate_test.go`, `TestKnowledgeBaseIntegration`, `fraud/fraud_test.go`, `TestKnowledgeSuite` | Yes |
| **API tests** | The whole app through real HTTP: router, middleware, every module | `internal/server/server_test.go` | Yes |
| **Generated-docs test** | The OpenAPI spec matches the live router | `internal/server/openapi_test.go` (`TestOpenAPI`) | Yes |
| **AI evaluation** | Quality thresholds of the AI baselines | `ai/eval/eval_test.go` and `go run ./cmd/aieval` | Partly |
| **Frontend tests** | Components and the API client | `frontend/src/**/*.test.ts(x)` with Vitest and jsdom | No |

### 2. Running the tests

```bash
# Everything that needs no database (integration tests are skipped, not failed)
go test ./...

# One package, verbose
go test -v ./internal/booking

# One test by name (a regular expression)
go test -run TestConcurrentBookingsForSameSlot -v -count=1 ./internal/booking

# With the race detector, as CI does
go test -race -count=1 ./...
```

`-count=1` disables Go's test cache, which matters for tests that talk to a database.

When `TEST_DATABASE_URL` is not set, the integration tests print:

```
TEST_DATABASE_URL not set; skipping integration test (see docs/learning-guide/14_TESTING_AND_DEBUGGING.md)
--- SKIP: TestConcurrentBookingsForSameSlot (0.00s)
```

That message points to this chapter, so here is how to enable them.

### 3. Integration tests with `TEST_DATABASE_URL`

`internal/testutil/db.go`:

```go
// NewDB creates a fresh, fully migrated database for one test and drops it at cleanup.
func NewDB(t testing.TB) *pgxpool.Pool
```

`TEST_DATABASE_URL` must point to a **PostgreSQL server where the tests may create and drop databases**. It is usually the `postgres` maintenance database. For each test, `NewDBURL`:

1. connects to that URL,
2. runs `CREATE DATABASE ss_test_<12 random hex chars>`,
3. connects to the new database and runs all migrations,
4. registers a cleanup that runs `DROP DATABASE IF EXISTS ... WITH (FORCE)`.

Every test gets an **isolated, fresh schema**. Tests do not see each other's rows, so they can run in any order, and nothing is left behind.

```bash
export TEST_DATABASE_URL="postgres://USER:PASSWORD@localhost:5432/postgres?sslmode=disable"
go test -count=1 ./...
```

Use a user that is allowed to create databases. The comment at the top of the `Makefile` gives the Docker Compose Postgres as an example (`servicesphere:servicesphere@localhost:5432/postgres`). The CI workflow (`.github/workflows/ci.yml`) runs a `pgvector/pgvector:pg17` service container and sets `TEST_DATABASE_URL` to it.

With a PostgreSQL server available, the whole Go suite is reported to pass. Without one, `go test ./...` passes with the database tests shown as `SKIP`. That second run was checked while writing this chapter.

**Fixtures.** `internal/testutil/fixtures.go` inserts minimal rows directly with SQL. `fx.User("customer")`, `fx.Provider()` (an approved provider working 09:00–17:00 every day with no notice period), `fx.Category()` and `fx.Service(...)` (an active 60-minute listing priced at 150000 poisha = ৳1,500). The comment sets a rule: "Tests that exercise a module's own write paths should use the module's service instead."

### 4. API tests: the whole system over HTTP

`internal/server/server_test.go` starts the **real application** behind `httptest`:

```go
pool, dbURL := testutil.NewDBURL(t)
...
for k, v := range map[string]string{
	"API_URL": "http://" + ln.Addr().String(), ...
	"APP_ENV": "test", "DATABASE_URL": dbURL, "REDIS_URL": "", "SMTP_HOST": "",
	"AI_PROVIDER": "none", ... "AI_EMBEDDING_PROVIDER": "local",
	"PAYMENT_GATEWAY": "sandbox", ...
	"ARGON2_MEMORY_KIB": "8192", "ARGON2_ITERATIONS": "1", "ARGON2_PARALLELISM": "1",
} {
	t.Setenv(k, v)
}
```

Notice the choices:

- **No Redis, no SMTP, no AI keys**, so the in-memory fallbacks and the baselines are exercised.
- **Cheaper Argon2 parameters**, so logging in during tests is fast.
- The port is bound *first*, so the sandbox payment provider delivers its signed webhooks to this test server and not to a developer's local API.

The test `client` behaves like a browser. It keeps cookies in a `cookiejar` and copies the `ss_csrf` cookie into the `X-CSRF-Token` header unless `noCSRF` is set.

What the API tests cover:

| Test | Rule it protects |
|---|---|
| `TestRoleChecksAreEnforcedByTheServer` | 22 role/URL combinations → 401 / 403 / 200 |
| `TestCSRFRequiredForCookieAuthenticatedWrites` | Writes without, or with a wrong, CSRF header → 403 |
| `TestAccessTokenErrors` | Expired → `token_expired`, forged or tampered → `token_invalid`, revoked → `session_revoked` |
| `TestAssistantBookingNeedsConfirmation` | AI proposes, human confirms, exactly once, owner only, tool calls audited |
| `TestAssistantConfirmRevalidatesTheSlot` | Confirm fails if the slot was taken in the meantime |
| `TestKnowledgeAnswersAreCitedAndScopedByRole` | Cited answers; no restricted documents for anonymous users |
| `TestAIRateLimit` | 429 after 20 questions per minute |
| `TestPaidBookingDisputeAndRefund` | Full money path through HTTP and background workers |
| `TestPaymentWebhookSignatures` | Unsigned, forged and stale webhooks → 401 |
| `TestRefreshTokenReuseRevokesTheSession` | Reusing a rotated refresh token → 401, and the newer token dies too (session revoked) |
| `TestLoginLockout` | Repeated wrong passwords lock the account (429 `account_locked`), even for the right password, until the lock expires |
| `TestIdempotentBookingReplay` | A retried `POST /bookings` with the same `Idempotency-Key` replays the stored response and books once; the same key with a different body → 422 `idempotency_key_reused` |
| `TestRetentionAndAccountDeletion` | `EnforceRetention` deletes exactly what is past its period, and account deletion removes or anonymises the user's data |
| `TestSearchAndRecommendationSwitches` | Admin switches: search falls back to keyword mode with a notice; recommendations stop using history |
| `TestSupportTicketTriageAndPrivacy`, `TestProviderAndAdminAI`, ... | Module-specific rules |

Asynchronous effects (jobs) are checked with a small polling helper instead of sleeps:

```go
func waitFor(t *testing.T, what string, cond func() bool) {
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
```

### 5. Techniques worth copying

- **Table-driven tests.** The role test is a slice of `{name, client, path, want}` cases run with `t.Run`. Adding a case is one line.
- **Injectable clocks.** `booking.Service.SetClock` ("used by tests") and the `now` function in `auth.TokenIssuer` let tests travel in time, for example to start a job that is "2 hours later". The NLP tests fix "now" to a known date so "tomorrow" is deterministic.
- **Concurrency tests with a gate.** Twenty goroutines wait on `<-gate`, and then `close(gate)` releases them together (chapter 05).
- **Test the final guard directly.** `TestExclusionConstraintIsFinalGuard` bypasses the service and inserts raw rows to prove the database constraint itself works.
- **Fakes at the HTTP boundary.** The LLM contract tests replace the provider with an `httptest.Server`, which exercises the real request/response code.
- **Make documentation drift a test failure.** `TestOpenAPI` fails when a route is missing from the spec (chapter 03).

### 6. Debugging a running system

**Start with the logs.** Every request produces one structured line with `method`, `path`, `status`, `duration_ms`, `ip` and `request_id`. Error responses include the same `request_id` in their JSON body, so you can go from "the user saw an error" to the exact log lines. For local work:

```bash
export LOG_FORMAT=text LOG_LEVEL=debug
go run ./cmd/api
```

(Health-check requests are logged at debug level, so they don't flood normal logs.)

**Then look at the database. Most of the system's state is visible in tables:**

| Question | Where to look |
|---|---|
| Did the event fire? | `outbox_events` (`dispatched_at`) |
| Did the job run? Why did it fail? | `jobs` (`status`, `attempts`, `last_error`, `run_at`) |
| What did the AI do? | `ai_usage_logs` (engine, status, error code), `ai_tool_calls`, `ai_pending_actions` |
| Who changed this booking? | `booking_status_history`, `audit_logs` (actor, action, IP, request ID) |
| Was the email "sent"? | `email_messages` (without `SMTP_HOST`, emails are logged and stored, not sent) |
| Is something locked? | `SELECT * FROM pg_stat_activity WHERE application_name = 'servicesphere';` and `pg_locks` |
| Why is a query slow? | `EXPLAIN (ANALYZE, BUFFERS) <query>` |

**Use the admin endpoints:** `GET /api/v1/admin/system` returns the version, uptime, pool statistics, queue counts (`queued`, `running`, `dead`, `failing`), `outbox_lag_seconds`, the Redis status and the AI provider. `GET /api/v1/admin/jobs` lists jobs, and dead jobs can be retried.

**Use a debugger when reading isn't enough.** The Go debugger Delve (`dlv debug ./cmd/api`) or your editor's Go debugging support can set breakpoints in handlers. Remember that the HTTP server's timeouts will fire while you sit at a breakpoint.

### 7. A debugging walkthrough

*"A customer says they confirmed a booking in the assistant but nothing happened."*

1. Ask for the error's `request_id`, or find the `POST /assistant/actions/{id}/confirm` line in the logs and its status.
2. A 409 means a business rule. `SELECT status, result FROM ai_pending_actions WHERE id = '...'` tells you whether it is `failed`, and `result` holds the public error (for example `slot_unavailable`).
3. `SELECT * FROM audit_logs WHERE entity_id = '...'` shows `assistant.action_failed` with the reason.
4. If the booking exists but the provider got no notification, check `outbox_events` and then `jobs` for `notification.from_event` with that event ID in its dedupe key.

## Why this design over alternatives

- **A real PostgreSQL database instead of mocks** for anything involving SQL: mocks cannot tell you that an exclusion constraint, `SKIP LOCKED` or a migration actually works.
- **One fresh database per test** instead of truncating tables between tests: slower to create, but there is no cross-test pollution, and tests can run in parallel safely.
- **Skipping without `TEST_DATABASE_URL`** instead of failing: a newcomer can run `go test ./...` immediately, and CI always sets the variable.
- **API tests over many handler unit tests:** permissions and CSRF are properties of the *assembled* router, so test them there.

## Common mistakes

- **Testing with `time.Now()` hard-coded inside logic.** Inject the clock.
- **`time.Sleep` to wait for background work.** Poll for a condition with a deadline instead.
- **Sharing one database between tests** and depending on the order they run in.
- **Mocking the database to test SQL.** You end up testing the mock.
- **Ignoring the race detector.** Run `-race` at least in CI.
- **Believing a test name.** Make sure a target does what its label says. `make test-short` used to run `go test -short`, but no test checks `testing.Short()`, so the flag changed nothing. It was fixed in the obvious way. The recipe is now `TEST_DATABASE_URL= go test -count=1 ./...`, labelled "tests that need no database". Clearing the variable makes every database test skip itself (see `NewDB` above), so the label is finally true.
- **Letting `./...` wander into other projects.** `./...` means every Go package below the current folder. That includes `frontend/node_modules`, where one npm package ships a Go package. `go.mod` now contains the directive `ignore ./frontend` (supported since Go 1.25), so `go test ./...`, `go vet ./...` and `go build ./...` skip the frontend completely. Remember this if you ever add a folder with its own vendored code.

## Try it yourself

1. Run `go test ./internal/booking -v` without `TEST_DATABASE_URL` and count the PASS and SKIP lines. Then set the variable and run it again.
2. While an integration test runs, list databases with `psql -c '\l'` and spot the `ss_test_...` database. Check it is gone afterwards.
3. Add a row to the `TestRoleChecksAreEnforcedByTheServer` table: a provider calling `GET /admin/fraud/flags` should get 403.
4. Run the frontend tests: `cd frontend && npm test`.
5. Break something on purpose (in a scratch copy): remove `customerOnly` from `POST /bookings` in `router.go`. Which test catches it? If none does, write one.

## Self-check questions

1. What does `testutil.NewDB` do, and why does every test get its own database?
2. Why do the API tests set `REDIS_URL` and `AI_PROVIDER` to empty and `none`?
3. How do the tests wait for background jobs without `time.Sleep(5 * time.Second)`?
4. Name three tables you would query to debug "the provider never got notified".
5. What is the advantage of `TestExclusionConstraintIsFinalGuard` bypassing the booking service?
