# 05 — SQL Transactions and Concurrency

## What problem it solves

Your backend never serves one user at a time. Two customers can press "Book 10:00" in the same millisecond. A browser can retry a request after a timeout. Four job workers can look at the same job queue. A payment provider can send the same webhook twice.

Without care, you get:

- **double bookings**: two customers get the same slot,
- **lost updates**: two writes overwrite each other,
- **duplicate side effects**: two charges, two emails,
- **half-done work**: the booking is saved but its history row is not.

Transactions and concurrency control are the tools that prevent these.

## Key ideas in two minutes

- A **transaction** groups statements so they all commit or all roll back (**A**tomicity). Other transactions do not see half-finished work (**I**solation).
- PostgreSQL's default isolation level is **READ COMMITTED**. Each statement sees data committed before *that statement* began, so two transactions can both read "slot is free" and then both insert.
- **Row locks** (`SELECT ... FOR UPDATE`) make other transactions that want the same row *wait* until you commit or roll back.
- **Constraints** (unique, exclusion) are checked by the database at write time and cannot be raced.
- **Idempotency** makes repeating an operation safe: the second attempt has no extra effect.

## How ServiceSphere does it

### 1. The transaction helper

Every multi-statement write goes through `database.WithTx` (`internal/platform/database/database.go`). It begins a transaction, runs your function, commits on success, and rolls back on an error or panic (chapter 02 shows the code).

The booking service uses it like this:

```go
err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
	// every statement here uses tx, not s.pool
	...
})
```

Inside the callback, **always use `tx`**. Using `s.pool` by mistake would run that statement outside the transaction.

### 2. Preventing double bookings: three layers

The comment on `Service.Create` in `internal/booking/service.go` lists the strategy:

```go
// Create books a slot. Concurrency strategy (see docs/learning-guide/05):
//  1. Lock the provider row (SELECT … FOR UPDATE): concurrent bookings for the
//     same provider queue up here, so availability is checked against a stable view.
//  2. Re-compute slots inside the transaction and verify the requested start.
//  3. INSERT. The exclusion constraint bookings_no_overlap is the final guard,
//     even against code paths that forget step 1.
```

And the code:

```go
if _, err := tx.Exec(ctx, `SELECT 1 FROM provider_profiles WHERE id = $1 FOR UPDATE`, si.ProviderID); err != nil {
	return err
}
sched, err := LoadSchedule(ctx, tx, si.ProviderID, in.StartsAt, uuid.Nil)
...
if !sched.Bookable(in.StartsAt, si.Duration, s.now()) {
	return errSlotTaken
}
...
err = tx.QueryRow(ctx, `INSERT INTO bookings (...) VALUES (...) RETURNING id`, ...).Scan(&id)
if database.IsExclusionViolation(err) {
	return errSlotTaken
}
```

Here is what happens when two customers race for the same slot:

```mermaid
sequenceDiagram
    participant A as Customer A tx
    participant DB as PostgreSQL
    participant B as Customer B tx
    A->>DB: SELECT provider FOR UPDATE (gets lock)
    B->>DB: SELECT provider FOR UPDATE (waits...)
    A->>DB: load schedule → 10:00 free
    A->>DB: INSERT booking 10:00
    A->>DB: COMMIT (lock released)
    DB-->>B: lock granted
    B->>DB: load schedule → 10:00 now busy
    B-->>B: return slot_unavailable (409)
```

Why have three layers when the constraint alone would do?

- **Layer 1 (the lock)** turns a race into a queue, so the loser gets a clean, early "slot taken" answer instead of a constraint error.
- **Layer 2 (re-checking inside the transaction)** also enforces the rules a constraint cannot express: working hours, minimum notice, the booking horizon, the slot grid.
- **Layer 3 (the exclusion constraint)** is the safety net. It still holds if someone writes a new code path that forgets the lock, or runs manual SQL.

Why lock the *provider* row and not a booking row? The booking row does not exist yet, so there is nothing to lock. The provider row stands for "this provider's calendar". This pattern is sometimes called *locking a parent row*.

**The proof** is in `internal/booking/booking_integration_test.go`. `TestConcurrentBookingsForSameSlot` releases 20 goroutines at once through a gate channel and expects exactly one success and 19 conflicts:

```go
if successes != 1 || conflicts != N-1 {
	t.Fatalf("successes=%d conflicts=%d, want 1 and %d", successes, conflicts, N-1)
}
```

`TestExclusionConstraintIsFinalGuard` bypasses the service entirely. It runs raw `INSERT`s and checks that PostgreSQL returns `23P01` for an overlap, while still allowing adjacent bookings and bookings that overlap a cancelled one.

### 3. Locking the row you are about to change

Status changes, cancellations and reschedules all start with `lockBooking`:

```go
// internal/booking/service.go
SELECT ... FROM bookings b JOIN provider_profiles pp ON pp.id = b.provider_id
WHERE b.id = $1 FOR UPDATE OF b
```

`FOR UPDATE OF b` locks only the booking row, not the joined provider row. Without this lock, a provider could "accept" while the customer "cancels" at the same moment, and both would read `pending` and both would write.

### 4. Atomic "compare-and-set" with a single UPDATE

Sometimes you don't need a lock at all. One `UPDATE ... WHERE <expected state> ... RETURNING` is atomic. Here is how the AI assistant claims a pending action (`internal/ai/assistant/assistant.go`):

```sql
UPDATE ai_pending_actions SET status = 'confirmed', decided_at = now()
WHERE id = $1 AND user_id = $2 AND status = 'pending' AND expires_at > now()
RETURNING action, args, conversation_id
```

If the customer double-clicks "Confirm", only one `UPDATE` can change `pending` to `confirmed`. The other matches zero rows and gets `409 action_already_confirmed`. The API test `TestAssistantBookingNeedsConfirmation` checks exactly this. The same idea appears in `auth/repository.go` `ConsumeUserToken`, where an email-verification or password-reset link can be used only once:

```sql
UPDATE user_tokens SET used_at = now()
WHERE token_hash = $1 AND purpose = $2 AND used_at IS NULL AND expires_at > now()
RETURNING user_id
```

### 5. Refresh-token rotation under a lock

`auth.Service.Refresh` (`internal/auth/service.go`) locks the refresh-token row (`RefreshTokenForUpdate` uses `FOR UPDATE OF t`). If the token was **already used**, someone is replaying a stolen token. The session is revoked inside the same transaction, the event is audited as `auth.refresh_reuse_detected`, and the caller gets a 401. Without the lock, two parallel refreshes with the same token could both succeed (chapter 06).

### 6. `FOR UPDATE SKIP LOCKED`: many workers, one queue

The job queue (`internal/jobs/jobs.go`) claims a job like this:

```sql
UPDATE jobs SET status = 'running', locked_at = now(), locked_by = $1, attempts = attempts + 1
WHERE id = (
	SELECT id FROM jobs
	WHERE status = 'queued' AND run_at <= now() AND kind = ANY($2)
	ORDER BY run_at, id
	FOR UPDATE SKIP LOCKED
	LIMIT 1
)
RETURNING id, kind, payload, attempts, max_attempts
```

`SKIP LOCKED` means: "if another worker has locked this row, don't wait; take the next one." Four workers can pull from the same table without blocking each other and without two of them getting the same job. The outbox dispatcher uses the same trick (chapter 09).

### 7. Idempotency keys: safe retries over an unreliable network

The client sends `Idempotency-Key: <uuid>` with `POST /bookings`. The middleware in `internal/platform/idempotency/idempotency.go` works like this:

```mermaid
flowchart TD
    A[Request with key] --> B["INSERT key + sha256(method, path, body)<br/>ON CONFLICT DO NOTHING"]
    B -->|inserted| C[Run handler, record response]
    C -->|status >= 500| D[DELETE key so the client can retry]
    C -->|otherwise| E[Store status + body, completed_at = now]
    B -->|already existed| F{Same request hash?}
    F -->|no| G[422 idempotency_key_reused]
    F -->|yes, not completed| H[409 request_in_progress]
    F -->|yes, completed| I["Replay stored response<br/>+ header Idempotent-Replayed: true"]
```

The table's primary key is `(user_id, key)`, so keys are scoped per user, and one user cannot replay another user's response. Server errors (5xx) delete the key, because the request did not succeed and a retry should run it again.

### 8. Never hold locks during network calls

`payment.Service.Initiate` (`internal/payment/service.go`) creates the `payments` row in a transaction, **commits**, and only then calls the payment provider:

```go
// Call the PSP outside the transaction: never hold row locks during network I/O.
sess, err := s.gateway.CreateCheckout(ctx, CheckoutRequest{ ... })
```

A slow payment provider would otherwise keep the booking row locked and block every other request that touches it.

### 9. Deduplicating external events

Payment webhooks can arrive twice. `HandleWebhook` inserts into `webhook_events` with `ON CONFLICT (gateway, event_id) DO NOTHING`. If the row already existed *and* was processed, it returns success without doing anything. `applyOutcome` then locks the payment `FOR UPDATE` and does nothing if the status is no longer `pending`: "already applied (idempotent)".

## Why this design over alternatives

| Alternative | Trade-off |
|---|---|
| **SERIALIZABLE isolation** for bookings | It would also prevent the race, but PostgreSQL then aborts conflicting transactions with `40001`, and the app must retry them. The explicit lock plus constraint is easier to reason about and test. |
| **Redis distributed lock** | It adds a second system whose failure modes (expiry while still working, failover) can break correctness. The database already has the data, so it can lock it. |
| **Application-level check only** (`SELECT` then `INSERT`) | This is the classic race; the 20-goroutine test would fail. |
| **Optimistic locking** with a `version` column | Good for edit forms. For "does any booking overlap this range", there is no single row to version. |

## Common mistakes

- **Doing the check outside the transaction** and the insert inside it.
- **Using the pool inside `WithTx`.** The statement then runs outside the transaction and is not rolled back.
- **Long transactions**: network calls, sleeping, or waiting for user input while holding locks.
- **Locking rows in different orders** in different code paths, which causes deadlocks (`40P01`). Pick one order, such as provider then booking, and stick to it.
- **Treating a constraint violation as a 500.** It is an expected business outcome, so map it to a 409 with a helpful message.
- **Retrying a non-idempotent request blindly**, for example retrying a `POST` on timeout without an idempotency key.

## Try it yourself

1. Run the concurrency test (see chapter 14 for `TEST_DATABASE_URL`):
   ```bash
   go test ./internal/booking -run TestConcurrentBookingsForSameSlot -v -count=1
   ```
2. In a scratch copy, delete the `FOR UPDATE` line in `Create` and run the test again. It should *still* pass, thanks to the exclusion constraint. Look at which errors the losers now get and why they are still mapped to 409.
3. Open two `psql` sessions. In the first, `BEGIN; SELECT * FROM provider_profiles WHERE id = '...' FOR UPDATE;`. In the second, run the same `SELECT ... FOR UPDATE` and watch it wait. `COMMIT` the first.
4. Send `POST /bookings` twice with the same `Idempotency-Key` and compare the responses and headers. Then change the body but keep the key.

## Self-check questions

1. Under READ COMMITTED, why can two transactions both see a slot as free?
2. Why does `Create` lock the provider row instead of a booking row?
3. What does `SKIP LOCKED` change compared with a plain `FOR UPDATE`?
4. How does a single `UPDATE ... WHERE status = 'pending' RETURNING ...` prevent a double confirmation?
5. Why does the idempotency middleware delete the key when the handler returns a 5xx?
