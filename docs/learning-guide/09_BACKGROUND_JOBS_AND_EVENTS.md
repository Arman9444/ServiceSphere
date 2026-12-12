# 09 — Background Jobs and Events

## What problem it solves

Not everything should happen while the user waits:

- Sending an email can take seconds, and the SMTP server might be down.
- Paying out a refund calls an external payment provider that can fail and needs retries.
- Computing embeddings for a new service listing is slow.
- Some work has to happen on a timer: expire stale bookings, reconcile payments, delete old data.

So we want **background jobs**. That raises a tricky question. How do you make sure that "booking created" and "notify the provider" either *both* happen or *neither* happens, when one is a database write and the other is a side effect?

The naive code is wrong in both orders:

```go
tx.Commit()          // booking saved
sendEmail()          // crash here → provider is never notified
```

```go
sendEmail()          // email sent
tx.Commit()          // fails → provider is notified about a booking that doesn't exist
```

## How ServiceSphere does it

ServiceSphere chains two patterns: a **transactional outbox** feeding a **PostgreSQL job queue** (ADR-009 and ADR-010).

```mermaid
flowchart LR
    subgraph TX["one database transaction"]
        A[INSERT booking] --> B["events.Publish → INSERT outbox_events"]
    end
    TX -->|commit| C[(outbox_events)]
    C --> D["Dispatcher (polls 300ms → 3s)"]
    D -->|"one job per subscriber,<br/>dedupe key evt:&lt;id&gt;:&lt;kind&gt;"| E[(jobs)]
    E --> F["Workers (WORKER_COUNT, default 4)"]
    F --> G["handler, e.g. notification.from_event"]
    G -->|may enqueue| E
```

### 1. Publishing an event = inserting a row

`internal/events/events.go`:

```go
func Publish(ctx context.Context, db database.DBTX, e Event) error {
	raw, err := json.Marshal(e.Payload)
	if err != nil {
		return fmt.Errorf("marshal event payload: %w", err)
	}
	_, err = db.Exec(ctx,
		`INSERT INTO outbox_events (event_type, aggregate_type, aggregate_id, payload) VALUES ($1, $2, $3, $4)`,
		e.Type, e.AggregateType, e.AggregateID, raw)
	return err
}
```

Because `db` is the **same transaction** as the business change, the event exists if and only if the booking exists. That is the whole trick of the outbox pattern. `booking.Service.Create` publishes `booking.created` right after its `INSERT` (chapter 05).

The event types are constants in the same file: `user.registered`, `booking.created`, `booking.status_changed`, `booking.rescheduled`, `payment.succeeded`, `payment.failed`, `refund.updated`, `review.created`, `service.changed`, `ticket.created`, `provider.verification_decided` and `knowledge.document_saved`.

### 2. The dispatcher: from events to jobs

`Dispatcher.DispatchBatch` runs in its own transaction:

```sql
SELECT id, event_type, aggregate_type, aggregate_id, payload, created_at
FROM outbox_events WHERE dispatched_at IS NULL
ORDER BY id FOR UPDATE SKIP LOCKED LIMIT $1
```

For each event, it enqueues one job per subscribed job kind, with a dedupe key:

```go
for _, kind := range d.subs[e.Type] {
	if err := jobs.Enqueue(ctx, tx, kind, e, jobs.Options{DedupeKey: fmt.Sprintf("evt:%d:%s", e.EventID, kind)}); err != nil {
		return err
	}
}
```

Then it sets `dispatched_at = now()` on the batch. The enqueuing and the marking commit together. If the dispatcher crashes halfway, nothing is marked and the batch is retried. Even if an event were dispatched twice, `ON CONFLICT (dedupe_key) DO NOTHING` in `Enqueue` would ignore the duplicate job.

Subscriptions are set up in `internal/app/app.go`:

```go
q.Register("notification.from_event", 30*time.Second, a.Notifications.FromEventJob)
for _, ev := range []string{events.BookingCreated, events.BookingStatusChanged, events.BookingRescheduled, events.RefundUpdated,
	events.ProviderVerification, events.ReviewCreated, events.TicketCreated} {
	d.Subscribe(ev, "notification.from_event")
}
```

And in `internal/app/modules.go`: `service.changed` → `embedding.service` (re-embed a listing) and `review.created` → the review-analysis job.

**Why not just enqueue jobs directly inside the business transaction?** You could, and the payment module does exactly that for refunds (`jobs.Enqueue(ctx, tx, JobProcessRefund, ...)`). The outbox adds **decoupling**. The booking module says "this happened" and does not need to know who cares. New subscribers can be added in `app.go` without touching `booking`.

### 3. The job queue: a table plus `SKIP LOCKED`

The `jobs` table (`migrations/0005_platform.up.sql`) has `status` (`queued`, `running`, `done`, `dead`), `attempts`, `max_attempts` (default 5), `run_at`, `locked_at`, `locked_by`, `last_error` and a `UNIQUE dedupe_key`. A partial index (`jobs_ready_idx`) keeps "find the next ready job" fast.

Each of the `WORKER_COUNT` goroutines loops over `RunOne` (`internal/jobs/jobs.go`):

1. **Claim** one ready job atomically with `UPDATE ... WHERE id = (SELECT ... FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING ...`. This sets `status='running'` and increments `attempts`. (Chapter 05 shows the full SQL.)
2. **Run** the handler with a per-kind timeout, detached from shutdown cancellation, inside `safeRun`, which converts a panic into an error.
3. **Record** the outcome:

```go
if runErr == nil {
	// status = 'done'
}
if errors.As(runErr, &perm) || job.Attempts >= job.MaxAttempts {
	// status = 'dead'  (dead-letter: needs a human)
}
next := time.Now().Add(Backoff(job.Attempts))
// status = 'queued', run_at = next, last_error = ...
```

When the queue is empty, a worker backs off from 500 ms up to 5 s between polls, "to reduce idle DB load".

### 4. Retries with exponential backoff and jitter

```go
// Backoff is exponential with jitter: ~2s, 4s, 8s … capped at 10 minutes.
func Backoff(attempt int) time.Duration {
	base := math.Min(float64(time.Second)*math.Pow(2, float64(attempt)), float64(10*time.Minute))
	jitter := 0.8 + rand.Float64()*0.4
	return time.Duration(base * jitter)
}
```

- **Exponential**: a struggling dependency gets more and more breathing room.
- **Capped**: never wait more than 10 minutes.
- **Jitter (±20%)**: if 1,000 jobs failed at the same moment, they will not all retry at the same moment (the "thundering herd").

Some failures will never succeed on retry, such as a malformed payload or a refund that does not exist. Handlers wrap those in `jobs.Permanent(err)` to go straight to `dead`:

```go
if err := job.Decode(&in); err != nil {
	return jobs.Permanent(err)
}
```

### 5. The reaper: recovering from crashed workers

If a worker process dies mid-job (out-of-memory, `kill -9`), the job stays `running` forever. Once a minute, the reaper requeues jobs that have been `running` for more than 10 minutes, with `last_error = 'requeued: worker lost'`.

This means a handler **can run more than once** for the same job. The queue gives *at-least-once* execution, so **handlers must be idempotent**:

- `notification.Notify` inserts with `ON CONFLICT (user_id, dedupe_key) DO NOTHING`, using the key `evt:<event id>`. A rerun does not create a second notification.
- The email job records messages in `email_messages` with a dedupe key `job:<job id>`.
- `ProcessRefundJob` checks the refund's status first and passes an idempotency key (`refund-<id>`) to the payment gateway.

### 6. Periodic jobs: the scheduler

`internal/jobs/scheduler.go` ticks every 15 seconds. For each periodic task, it enqueues a job whose dedupe key contains the **time bucket**:

```go
bucket := now.Truncate(t.Every).Unix()
key := fmt.Sprintf("periodic:%s:%d", t.Kind, bucket)
```

With `Every = 5m`, every tick within the same 5-minute bucket produces the same key, so only one job is created. As the comment says, this is what makes it safe when "several instances run the scheduler". No leader election is needed, because the unique index does the coordination.

Periodic tasks registered in `app.go` and `modules.go`:

| Kind | Every | What it does |
|---|---|---|
| `booking.expire` | 5 min | `Bookings.ExpireStale` |
| `payment.reconcile` | 10 min | Ask the gateway about payments pending for more than 10 min |
| `maintenance.retention` | 24 h | Delete old outbox rows, done jobs, idempotency keys, read notifications, ... |
| `review.analyze_backfill` | 5 min | Analyse reviews that have no analysis yet |
| `embedding.backfill` (`search.JobEmbedBackfill`) | 1 h | Embed anything missing an embedding |
| `analytics.train_models` | 24 h | Retrain the cancellation-risk model |
| `fraud.scan` | 6 h | Run the fraud rules |

Periodic tasks are enqueued with `MaxAttempts: max(t.Attempts, 1)`, so a failed run is not retried. The next bucket simply runs it again.

### 7. Data retention

`retentionJob` in `internal/app/app.go` is a one-line job handler. It calls the exported method `(*App).EnforceRetention`, so tests can run the same code directly. Among other things, it deletes:

| Data | Deleted after |
|---|---|
| Outbox events (dispatched) | 7 days |
| `done` jobs (completed) | 7 days |
| `dead` jobs (last updated) | 30 days |
| Idempotency keys | 2 days |
| Read notifications | 90 days |
| Processed `webhook_events` | 90 days |
| `ai_tool_calls` | 90 days |
| `recommendation_events`, `search_history` | 180 days |
| `ai_usage_logs` | 365 days |
| Embeddings whose service, knowledge chunk or ticket no longer exists | at the next run |

The full list (expired tokens, sessions, pending actions, stored emails) is in the function.

**`audit_logs` are deliberately kept.** The comment explains: "they are the append-only security and financial trail".

**Dead jobs get 30 days.** They need a human. Admins can list them (`GET /admin/jobs`) and retry them (`POST /admin/jobs/{id}/retry`, `internal/ops/ops.go`), which resets `attempts` to 0. After 30 days without activity they are deleted.

**Account deletion is the other half of data minimisation.** When a user deletes their account (`internal/user/user.go`), one transaction:
- anonymises the user row;
- deletes their favourites, search history, conversations, notifications, `recommendation_events` and `ai_pending_actions`;
- keeps their `ai_tool_calls` rows for the statistics, but clears the arguments and the link to the person (`UPDATE ai_tool_calls SET args = '{}', user_id = NULL`).

`TestRetentionAndAccountDeletion` in `internal/server/server_test.go` covers both retention and account deletion.

### 8. Where workers run

- `cmd/api` runs the workers in-process when `WORKERS_ENABLED=true` (the default), which is simple for development.
- `cmd/worker` runs only the workers. The Docker Compose stack runs a separate `worker` container and sets `WORKERS_ENABLED=false` on the API (chapter 15).

Because claiming uses `SKIP LOCKED` and scheduling uses dedupe keys, running several worker processes at once is safe.

## Why this design over alternatives

| Alternative | Why not here |
|---|---|
| **Redis queue** (e.g. a list with BRPOP) | It cannot share a transaction with the business write, so you are back to the dual-write problem. You also need persistence settings to avoid losing jobs. |
| **Kafka / RabbitMQ** | They are great at large scale, but they are another system to operate, and you still need an outbox to publish reliably. PostgreSQL handles this volume comfortably. |
| **`go func() { sendEmail() }()`** | The work is lost on restart, with no retries and no visibility. |
| **Cron + scripts** | No dedupe, no retries, no shared code. The scheduler gives cron-like timing with queue semantics. |

The cost of the PostgreSQL queue: polling adds a small, constant load, and throughput is limited compared with dedicated brokers. ADR-009 accepts this for the project's scale.

## Common mistakes

- **Doing side effects before commit**, or outside the transaction, without an outbox.
- **Non-idempotent handlers.** Assume every job can run twice.
- **Retrying permanent errors forever.** Use a dead-letter state and alert on it.
- **Retrying without backoff or jitter.** You will DDoS your own dependency.
- **Holding a transaction open while calling an external API inside a job.** `ProcessRefundJob` calls the gateway first and *then* opens a short transaction to record the result.
- **Forgetting retention.** Outbox and job tables grow forever.

## Try it yourself

1. Create a booking and immediately run:
   ```sql
   SELECT id, event_type, dispatched_at FROM outbox_events ORDER BY id DESC LIMIT 3;
   SELECT id, kind, status, attempts, dedupe_key FROM jobs ORDER BY id DESC LIMIT 5;
   ```
   Watch `dispatched_at` fill in and the `notification.from_event` job go to `done`.
2. Stop the SMTP server (if you configured one) and send a password-reset email. Watch `attempts`, `run_at` and `last_error` change as the job retries.
3. Write a test handler that panics, register it, enqueue a job, and confirm it ends up `dead` with `last_error` starting with `panic:` after `max_attempts`.
4. As an admin, call `GET /api/v1/admin/system` and read `queue` and `outbox_lag_seconds`.

## Self-check questions

1. What is the dual-write problem, and how does the transactional outbox solve it?
2. Why must job handlers be idempotent even though `SKIP LOCKED` prevents two workers from claiming the same job at the same time?
3. Why does the backoff include random jitter?
4. How can several instances run the scheduler without creating duplicate periodic jobs?
5. What is the difference between a job that is `queued` with a `last_error` and a job that is `dead`?
