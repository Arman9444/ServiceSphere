# 19 — Practice Exercises

Reading code teaches you a lot. Changing it teaches you more. These exercises extend ServiceSphere itself. They are graded:

- **Easy (E)**: one file or one concept, about an hour.
- **Medium (M)**: several files, needs tests, half a day.
- **Hard (H)**: a small feature across migration, service, HTTP, events and tests, one or more days.

## Ground rules

1. **Work on a copy or a branch.** Never practise on a shared database. Use `TEST_DATABASE_URL` (chapter 14).
2. **Every exercise ends with a test.** If you cannot write a test for it, you don't understand it yet.
3. **Run the whole suite** before calling it done: `go vet ./... && go test -race -count=1 ./...`, plus `go run ./cmd/aieval -offline` if you touched AI code.
4. **Keep the patterns.** Thin handlers, rules in services, SQL constraints as the final guard, side effects through the outbox, `apperr` kinds for errors.
5. If you add or change a route, update the generated API docs (`UPDATE_OPENAPI=1 ... go test ./internal/server -run TestOpenAPI`). Otherwise `TestOpenAPI` fails, as designed (chapter 03).

---

## Easy

### E1. Worked example: one source of truth for the version
This exercise is already done, so read it as a worked example. Earlier, `GET /api/v1/meta` returned a hard-coded `"version": "1.0.0"`, while the Docker build and `make build` stamped the real version into `internal/ops.Version` with `-ldflags -X`, and `/admin/system` reported that value. Two endpoints gave two different answers to the same question.

The fix was one line in `meta` (`internal/server/router.go`):

```go
"version":         ops.Version,
```

- **Verify it yourself:** find the module path in `go.mod`, build with `go build -ldflags "-X <module path>/internal/ops.Version=test123" ./cmd/api`, run that server against your own database, and check that both `/api/v1/meta` and `/api/v1/admin/system` show `test123`.
- **Learn:** build-time variables; a value that two places report should come from one variable, not two literals.

### E2. Add a knowledge-base article
Create `knowledge/docs/service-areas.md` with front matter (`title`, `visibility: public`) and two headed sections.

- **Done when:** after a restart, `POST /api/v1/knowledge/ask` about your topic returns `found: true` with a citation to your file. A question your article does *not* answer still returns not-found.
- **Learn:** embedding files, `SyncBuiltins`, chunking by heading (chapter 11).

### E3. Pin down a boundary in the refund policy
Add cases to `TestCancellationPolicy` (`internal/booking/slots_test.go`) for a customer cancelling **exactly** 24 h before the start, and 1 nanosecond less.

- **Done when:** both cases pass and you can explain why `>=` gives 100% at exactly 24 h.
- **Learn:** boundary testing of pure functions.

### E4. Extend the role-check table
Add rows to `TestRoleChecksAreEnforcedByTheServer`: a provider calling `GET /admin/fraud/flags` (403), an anonymous user calling `GET /me/notifications` (401), and an admin calling `GET /admin/fraud/rules` (200).

- **Learn:** table-driven API tests, the route groups in `router.go` and `modules.go`.

### E5. Unit-test `writesOnly`
`writesOnly` in `internal/server/modules.go` wraps a middleware so that it applies only to non-GET/HEAD requests. It puts the `support_write` rate limit on creating tickets without limiting reads (chapter 08). Right now it is only exercised indirectly.

- **Task:** write a table-driven test in `internal/server` that wraps a handler with `writesOnly(mw)`, where `mw` is a fake middleware that records it was called and returns 429. Use `httptest.NewRecorder` and requests with `GET`, `HEAD`, `POST`, `PATCH` and `DELETE`.
- **Done when:** the test shows that GET and HEAD reach the handler without touching `mw`, the other methods get 429, and `go test ./internal/server -run WritesOnly` passes **without** `TEST_DATABASE_URL`. A pure middleware test needs no database.
- **Learn:** testing middleware in isolation, table-driven tests, keeping fast tests fast.

### E6. Teach the date parser a new phrase
`nlp.ParseWhen` supports today, tomorrow, day after tomorrow, weekday names, dates, clock times and day parts (see the comment in `internal/ai/nlp/when.go`). It does not support "in 3 days".

- **Task:** add "in N days" (and the Bangla equivalent if you can), with cases in `TestParseWhen` and in the `date_time_parsing` eval suite.
- **Done when:** `go test ./internal/ai/nlp` and `go run ./cmd/aieval -offline` pass.
- **Learn:** deterministic NLP, regression suites.

---

## Medium

### M1. Booking reminders
Send customers a notification 24 hours before a confirmed booking.

- **Hints:** add a periodic job kind (for example `booking.remind`, every 15 minutes) in `app.periodicTasks` and `registerJobs`. Query confirmed bookings starting in the next 24–25 hours. Call `notification.Service.Notify` with a dedupe key such as `remind:<booking id>`, so overlapping runs cannot send twice.
- **Done when:** an integration test creates a confirmed booking (fixtures plus `SystemTransition`, or `SetClock`), runs the job handler twice, and finds exactly **one** notification.
- **Learn:** the scheduler, idempotent jobs (chapter 09).

### M2. Per-account login throttling
Today, login is limited per IP (30/min) and accounts lock after 10 failures.

- **Task:** add a second limiter keyed by the **normalised email** (for example 10 attempts per 10 minutes) so an attacker rotating IPs is still slowed.
- **Hints:** a `KeyFunc` cannot read the JSON body without consuming it, so do it inside `auth.Service.Login` with the injected `ratelimit.Limiter`. Return `apperr.RateLimited`.
- **Done when:** an API test shows the 11th attempt from different `X-Real-IP` values (with `TRUST_PROXY=true`) gets 429.

### M3. Keyset pagination for the audit log
`GET /admin/audit-logs` uses offset pagination, which gets slow on deep pages.

- **Task:** add an optional `?after=<created_at>,<id>` cursor. Order by `(created_at DESC, id DESC)` and return `next_cursor` in `meta`.
- **Done when:** a test inserts 250 rows and pages through all of them with no duplicates or gaps, even when new rows are inserted between pages.
- **Learn:** keyset pagination, composite ordering, and why offsets drift.

### M4. A token-bucket rate limiter
Chapter 08 compared fixed windows with token buckets. Build one.

- **Task:** implement `ratelimit.Limiter` as a token bucket, in memory and in Redis (a Lua script storing `tokens` and `last_refill` in a hash with an expiry).
- **Done when:** unit tests with an injected clock show a burst of `capacity` requests allowed, then a steady rate of `refill per second`, and no 2× burst at boundaries. The Redis version is tested against a real Redis, or an in-process fake such as `miniredis` (you would add it as a test dependency; `go.mod` has none today).
- **Learn:** atomic scripts, clocks in tests, algorithm trade-offs.

### M5. Stop the cache stampede
When `catalog:categories:v1` expires under load, every concurrent request runs the same query.

- **Task:** wrap the loader in `cache.GetJSON` with `golang.org/x/sync/singleflight`, keyed by the cache key.
- **Done when:** a test with 50 goroutines and a counting loader shows `load` ran once.
- **Learn:** thundering herd, request coalescing.

### M6. Receipt email on successful payment
`payment.succeeded` is published (`applyOutcome`), but the notification module does not subscribe to it. Customers get "Booking confirmed" from the status change instead.

- **Task:** add a subscriber that emails a receipt (amount in taka, booking reference, link to `GET /bookings/{id}/invoice`).
- **Done when:** in `TestPaidBookingDisputeAndRefund` style, after payment, `email_messages` contains exactly one receipt even if the job runs twice.
- **Learn:** the outbox's decoupling: you add behaviour without touching `payment`.

### M7. A new guardrail
Find a rule that is only *asked for* in the assistant's system prompt (chapter 12, exercise 5), such as "under 120 words".

- **Task:** enforce it in code after generation, or prove that it can't be enforced, and add an eval guardrail case.
- **Learn:** the difference between prompting and enforcing.

---

## Hard

### H1. Promo codes
Admins create codes (percentage or fixed amount, max uses, validity window). Customers apply a code when booking.

- **Migration** `0007_promos.up.sql`: `promo_codes` with `CHECK`s (percentage 1–100, `max_uses > 0`), and `promo_redemptions (promo_id, booking_id UNIQUE)`.
- **Rules:** the discount is computed in `booking.Service.Create` **inside the same transaction**. Usage must not exceed `max_uses` even under concurrency: use `UPDATE promo_codes SET used = used + 1 WHERE id = $1 AND used < max_uses RETURNING ...` (compare-and-set, chapter 05). Money stays in integer poisha, and the fee is applied to the discounted price.
- **Done when:** a 20-goroutine test against a code with `max_uses = 5` gives exactly 5 discounted bookings. Cancelling a booking returns the use (decide and document whether it should).

### H2. Waitlist for a fully booked slot
A customer can join a waitlist for a provider and day. When a booking for that day is cancelled, rejected or expires, the first waiting customers are notified.

- **Hints:** subscribe a new job kind to `booking.status_changed` in `app.registerJobs` and filter on `to` ∈ {cancelled, rejected, expired}. Dedupe per waitlist entry and event. Do **not** auto-book; just notify. (Why? Think about human-in-the-loop and payment.)
- **Done when:** integration tests cover notification order, no duplicates on job retry, and no notification for statuses that do not free a slot.

### H3. An AI `reschedule_booking` action
Add a third pending-action kind.

- **Migration:** extend the `CHECK (action IN ('create_booking', 'cancel_booking'))` on `ai_pending_actions`. You cannot edit migration 0006, so write a new migration that drops and re-adds the constraint.
- **Assistant:** add a PREPARE-only tool with a strict schema (booking reference, new `date-time`), a `proposeReschedule` that checks `AllowedActions` and real slots, the baseline intent, and a new branch in `Confirm` that calls `Bookings.Reschedule`.
- **Done when:** API tests mirror `TestAssistantBookingNeedsConfirmation` and `TestAssistantConfirmRevalidatesTheSlot` for rescheduling. Another customer's booking reference yields "not found", never a proposal.

### H4. Wake the dispatcher with LISTEN/NOTIFY
The outbox dispatcher polls (300 ms, backing off to 3 s).

- **Task:** have `events.Publish` also run `pg_notify('outbox', '')` inside the transaction (a notification is only delivered on commit). Have the dispatcher `LISTEN` on a dedicated connection and wake up immediately, keeping polling as the fallback.
- **Done when:** a benchmark or test shows lower outbox lag, and killing the listening connection does not lose events.
- **Learn:** why "notify" can never replace the durable table: notifications are not stored.

### H5. Metrics endpoint
There is no metrics endpoint yet. Today, `/admin/system` and the logs are the observability tools (chapter 16).

- **Task:** add a `/metrics` endpoint (Prometheus text format), protected (internal network or a token). It should expose a request count and duration histogram by route pattern and status, job outcomes by kind, outbox lag, DB pool stats and AI calls by engine.
- **Hints:** use chi's route pattern (`chi.RouteContext(r.Context()).RoutePattern()`) rather than the raw path, to avoid unbounded label cardinality.
- **Done when:** a test scrapes `/metrics` after a few requests and finds the expected series. You can also explain why user IDs must never be labels.

### H6. Multi-instance correctness test
The in-memory fallbacks are single-instance only (chapter 08).

- **Task:** write a test that builds **two** `app.App` instances sharing one database and one Redis. Show that (a) a rate limit is shared across both, (b) revoking a session on instance A takes effect on instance B immediately, and (c) a notification created by A's worker reaches an SSE subscriber on B.
- **Then** run the same test without Redis and document which assertions fail and why.
- **Learn:** what "stateless service" really requires.

---

## Self-assessment

After finishing at least two exercises from each level, you should be able to answer yes to all of these:

- Can I add a migration, and explain why I never edit an old one?
- Can I put a business rule in the right layer and test it without HTTP?
- Can I make a background job idempotent and prove it with a test?
- Can I explain where concurrency could break my feature, and which lock or constraint prevents it?
- Can I add an AI capability without giving the model any power the user did not explicitly confirm?
