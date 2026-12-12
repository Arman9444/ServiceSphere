# 17 — Complete Code Walkthrough: An AI-Assisted Booking, End to End

This chapter follows **one real flow** through the whole codebase, file by file:

> A logged-in customer types *"book the first one tomorrow at 10:00"* in the AI assistant (after searching for "AC repair"), sees a booking card, presses **Confirm**, and the provider gets a notification.

Read it with the files open. Every step names the function that runs. The flow is the same one the API tests `TestAssistantBookingNeedsConfirmation` and `TestAssistantConfirmRevalidatesTheSlot` drive (`internal/server/server_test.go`), so you can also step through it in a debugger.

## The map

```mermaid
sequenceDiagram
    autonumber
    participant B as Browser
    participant N as Next.js (frontend)
    participant MW as Go middleware chain
    participant AH as assistant.Handler
    participant AS as assistant.Service
    participant BS as booking.Service
    participant DB as PostgreSQL
    participant W as Workers (dispatcher + queue)
    participant NS as notification.Service

    B->>N: POST /api/v1/assistant/conversations/{id}/messages (SSE)
    N->>MW: proxy stream to Go API
    MW->>AH: RequestID → ... → RateLimit → Auth → CSRF → RequireRole(customer) → aiLimit
    AH->>AS: Send(ctx, principal, conv, text, emit)
    AS->>AS: Enabled("assistant")? → LLM agent or baseline
    AS->>BS: AvailableSlots (re-check proposed slot)
    AS->>DB: INSERT ai_pending_actions (expires in 15 min)
    AS-->>B: SSE: meta, token..., card, action, done
    B->>N: POST /api/v1/assistant/actions/{id}/confirm
    N->>MW: rewrite to Go API
    MW->>AH: confirm
    AH->>AS: Confirm(ctx, principal, actionID)
    AS->>DB: UPDATE ai_pending_actions ... WHERE status='pending' RETURNING
    AS->>BS: Create(... Source: "assistant")
    BS->>DB: BEGIN; lock provider; re-check slot; INSERT booking (EXCLUDE guard); history; outbox; audit; COMMIT
    AS-->>B: 200 {"status": "executed", "result": booking}
    W->>DB: outbox → jobs (notification.from_event)
    W->>NS: FromEventJob
    NS->>DB: INSERT notification (dedupe) ; enqueue email job
    NS-->>B: pub/sub → SSE "notification" to the provider's browser
```

## Part 1: The message request

### Step 1. Browser → Next.js

The chat page sends the message with `Accept: text/event-stream`. Normal API calls pass through the generic `/api/*` rewrite in `frontend/next.config.ts`. Streaming endpoints are different: the comment in that file explains that "Next's gzip layer would buffer them". So this one is served by a route handler, `frontend/src/app/api/v1/assistant/conversations/[id]/messages/route.ts`, which calls `proxyStream(...)` to pipe the upstream body through unbuffered. The browser's cookies (`ss_access`, `ss_csrf`) and the `X-CSRF-Token` header travel with it.

This hop is how it works in local development and in the dev Docker stack. The production setup in `deploy/` works differently. There, Caddy sends every `/api/*` request straight to the Go API, so this Next.js route handler is skipped (chapter 16).

### Step 2. Global middleware (`internal/server/router.go`)

In order (chapter 03):

1. `chimw.RequestID`: the request gets an ID.
2. `ClientMeta`: IP and user agent go into the context (`reqctx`).
3. `Logger`: one log line is written *after* the handler finishes.
4. `Recover`: any panic below becomes a 500.
5. `SecurityHeaders`, `CORS`.

### Step 3. `/api/v1` middleware

6. `DrainBody`, `BodyLimit(6 << 20)`.
7. `limit("global", 600, time.Minute)`: `ratelimit.Limiter.Allow` with key `global:ip:<ip>` (chapter 08).
8. `a.AuthMW.Optional` (`internal/auth/middleware.go`): reads `ss_access`, verifies the JWT (HS256 pinned, issuer, audience, expiry), then calls `auth.Service.SessionActive(sid)`, usually a cache hit on `sess:<sid>`. On success it stores the `Principal{UserID, Role, SessionID}` in the context.
9. `auth.CSRF`: this is a `POST` with auth cookies, so the `ss_csrf` cookie must equal the `X-CSRF-Token` header (constant-time compare). Otherwise the response is `403 csrf_failed`.

### Step 4. Route-specific middleware

The assistant routes are mounted in `internal/server/modules.go`:

```go
r.With(auth.RequireRole(auth.RoleCustomer)).Route("/assistant", func(r chi.Router) {
	m.assistant.Routes(r)
	r.With(m.aiLimit("assistant_message", 20)).Post("/conversations/{id}/messages", m.assistant.Send)
})
```

10. `requireAuth` (from the authenticated group in `router.go`): the principal is already present, so it passes.
11. `RequireRole(customer)`: providers and admins get 403 (also covered by the role test).
12. `aiLimit("assistant_message", 20)`: 20 messages per minute, keyed **by user** (`byUserOrIP`).

### Step 5. The handler (`internal/ai/assistant/handler.go`, `Handler.Send`)

It decodes `{"content": "..."}` and sees `Accept: text/event-stream`. It then extends the write deadline to 3 minutes with `http.NewResponseController`, because "model + tools can exceed the server's default write timeout". It sets SSE headers and defines `emit`, which writes `event: <name>\ndata: <json>\n\n` and flushes. Finally it calls the service.

### Step 6. The service (`internal/ai/assistant/assistant.go`, `Service.Send`)

```go
if err := s.requireCustomer(p); err != nil { ... }        // defence in depth
v.Len("content", content, 1, 2000)
conv, st, err := s.loadConversation(ctx, nil, p, convID, false)  // 404 if not yours
lang := nlp.DetectLanguage(content)                       // "en" or "bn"
INSERT INTO conversation_messages (..., 'user', content)
```

Then it chooses the engine:

```go
if s.ai.Enabled(ctx, "assistant") {
	emit("meta", ... "engine": "llm" ...)
	text, err = s.runLLM(ctx, t, content)
	if err != nil { /* fall back: emit meta with fallback: true */ }
} else {
	emit("meta", ... "engine": "baseline" ...)
}
if engine == "baseline" {
	s.ai.LogBaseline(ctx, &p.UserID, "assistant", "rules")
	text = s.runBaseline(ctx, t, content)
	streamText(emit, text)
}
```

In development (no key), `Router.Enabled` returns false and we take the **baseline** path.

### Step 7a. Baseline path (`internal/ai/assistant/engine.go`)

The dialogue manager:

- classifies the intent with `nlp.ClassifyIntent` ("book the first one ..." → a booking intent),
- resolves "the first one" with `nlp.Ordinal` against the services stored in `conversations.state` by the earlier "AC repair" search,
- parses "tomorrow at 10:00" with `nlp.ParseWhen` in the provider's time zone,
- runs the booking flow (`bookFlow` → `bookSlot`), which ends in `proposeBooking`.

Each capability it uses is recorded in `ai_tool_calls` by `t.tool(...)`, with args `{"engine":"baseline", ...}`.

### Step 7b. LLM path (if a key were configured)

`runLLM` loads the last 12 messages, builds `systemPrompt` (rules plus the conversation state for "the first one"), and calls `agent.Runner.Run` with the 11 tools (chapter 12). The model would typically call `check_availability` and then `create_booking`. For each call, the runner checks the tool exists, runs `ValidateArgs`, runs the handler with a timeout, and audits in `ai_tool_calls`. Both handlers use the same `proposeBooking` as the baseline.

### Step 8. Proposing, not booking (`tools.go`, `proposeBooking`)

```go
day, err := t.s.d.Bookings.AvailableSlots(ctx, serviceID, start.In(loc).Format("2006-01-02"))
...
if !ok {
	return nil, errSlotGone
}
...
return t.s.createAction(ctx, t, "create_booking", summary, params)
```

The slot is checked against the **real booking engine** (`booking.Service.AvailableSlots` → `LoadSchedule` → `Schedule.Slots`, chapter 07), never against what the model said. `createAction`:

```sql
UPDATE ai_pending_actions SET status = 'cancelled', decided_at = now()
 WHERE user_id = $1 AND conversation_id = $2 AND action = $3 AND status = 'pending';   -- replace older proposal
INSERT INTO ai_pending_actions (user_id, conversation_id, action, args, summary, expires_at)
 VALUES (..., now() + '900 seconds'::interval) RETURNING id, expires_at;
```

`t.action(a)` emits an `action` event, and the browser shows a card with **Confirm** and **Cancel** buttons.

### Step 9. Finishing the turn

`Send` stores the assistant message (with cards, actions and `engine`) and the updated `conversations.state` in one transaction, then emits `done`. After the handler returns, the `Logger` middleware writes the request log line.

**State after part 1:** one `ai_pending_actions` row with status `pending`. **No booking exists.**

## Part 2: The confirmation

### Step 10. Request and middleware

`POST /api/v1/assistant/actions/{id}/confirm` goes through the generic Next.js rewrite and then the same chain as steps 2–4, without the AI rate limit. CSRF applies again, because this is a cookie-authenticated write.

### Step 11. Claiming the action atomically (`Service.Confirm`)

```sql
UPDATE ai_pending_actions SET status = 'confirmed', decided_at = now()
WHERE id = $1 AND user_id = $2 AND status = 'pending' AND expires_at > now()
RETURNING action, args, conversation_id
```

- Wrong user → zero rows → it looks the row up under `user_id = $2` → not found → **404**.
- Double click → the second `UPDATE` matches nothing → **409 `action_already_confirmed`**.
- Too late → **409 `action_expired`** (and the row is marked expired).

### Step 12. The real booking (`internal/booking/service.go`, `Service.Create`)

```go
b, err = s.d.Bookings.Create(ctx, p, booking.CreateInput{ServiceID: sid, StartsAt: start,
	CustomerNotes: ..., Address: ..., Source: "assistant"})
```

Here the AI layer hands over to the ordinary booking code. This is the same function `POST /bookings` uses. Inside `database.WithTx`:

1. `loadServiceInfo`: is the service active, not deleted, its provider approved and its user active? You also cannot book your own service.
2. `SELECT 1 FROM provider_profiles WHERE id = $1 FOR UPDATE` serialises bookings for this provider.
3. `LoadSchedule` and `Bookable(start, duration, now)` re-check the slot **inside the transaction**.
4. Fee calculation: `price × PLATFORM_FEE_BPS / 10 000`.
5. `INSERT INTO bookings (... status 'pending', source 'assistant', reference SS-XXXXXX ...)`. If another transaction somehow inserted an overlapping active booking, PostgreSQL raises `23P01` on **`bookings_no_overlap`**, and the code maps it to `errSlotTaken` → **409 `slot_unavailable`**.
6. `insertHistory` (`booking_status_history`: "" → pending, "booking requested").
7. `events.Publish(ctx, tx, BookingCreated{booking_id, customer_id, provider_user_id, service_id})` → `INSERT INTO outbox_events`, **in the same transaction**.
8. `audit.Write(... "booking.created" ...)` → `audit_logs`, with IP and request ID from the context.
9. `COMMIT`.

### Step 13. Recording the result

- **On success:** the action's `result` gets `{booking_id, reference, status}`, an audit row `assistant.action_confirmed` is written, and a note is added to the conversation. The response is `200 {"data": {"status": "executed", "kind": "create_booking", "result": {...booking...}}}`.
- **On failure** (for example the slot was taken between steps 8 and 12): the action becomes `failed` with the public error, an audit row `assistant.action_failed` is written, and the customer gets the 409. `TestAssistantConfirmRevalidatesTheSlot` checks this case.

**State after part 2:** one `bookings` row (`pending`, `source = 'assistant'`), one history row, one `outbox_events` row (`dispatched_at IS NULL`) and audit rows. The HTTP request is finished. Everything else is asynchronous.

## Part 3: After the response

### Step 14. Outbox → job (`internal/events/events.go`, `Dispatcher.DispatchBatch`)

Within about 300 ms, the dispatcher (running inside `cmd/api` or `cmd/worker`) runs:

```sql
SELECT ... FROM outbox_events WHERE dispatched_at IS NULL ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 100
```

`booking.created` has one subscriber, `notification.from_event` (registered in `internal/app/app.go`). It enqueues a job with dedupe key `evt:<event id>:notification.from_event` and marks the event dispatched, in one transaction.

### Step 15. A worker claims the job (`internal/jobs/jobs.go`, `Queue.RunOne`)

One of the `WORKER_COUNT` goroutines claims it with `UPDATE ... WHERE id = (SELECT ... FOR UPDATE SKIP LOCKED LIMIT 1)`. It runs the handler with a 30-second timeout (the registered timeout for this kind), detached from shutdown cancellation, with panic recovery.

### Step 16. Building the notification (`internal/notification/notification.go`, `FromEventJob`)

For `booking.created`, it loads the customer's name and the local start time:

```go
return s.Notify(ctx, uid("provider_user_id"), "booking.requested", "New booking request",
	fmt.Sprintf("%s requested %s for %s (%s). Accept or decline it soon — unanswered requests expire after 24 hours.", ...),
	map[string]any{"booking_id": env.AggregateID, "link": "/provider/bookings/" + env.AggregateID}, key, true)
```

`Notify`:

1. `INSERT INTO notifications ... ON CONFLICT (user_id, dedupe_key) DO NOTHING`, with key `evt:<event id>`. A retried job cannot notify twice.
2. `broker.Publish("notif:<provider user id>", ...)`. If the provider has the app open, their SSE stream (`GET /me/notifications/stream`) receives `event: notification` immediately. With Redis, this works even when the worker and the provider's API connection are in different processes.
3. Because `email = true`: `jobs.Enqueue(mailer.JobKind, ...)` with dedupe key `email:evt:<id>:<user id>`.

### Step 17. The email job (`SendEmailJob`)

It renders the template, records it in `email_messages` (dedupe `job:<job id>`), and sends via SMTP. Without `SMTP_HOST`, the log mailer just logs it. A send failure returns an error, so the job is **retried with exponential backoff** (chapter 09).

### Step 18. What happens next (briefly)

- The provider **accepts** (`POST /bookings/{id}/status` → `Transition` → `applyTransition`) → `booking.status_changed` → the customer gets a "Booking accepted" notification ("... was accepted. Complete payment to confirm your slot.").
- The customer **pays** → signed webhook → `applyOutcome` → `SystemTransition(..., confirmed)`. Only the system actor may confirm.
- If nobody acts, `booking.expire` (every 5 minutes) moves it to `expired`, and the slot is free again.

## What to notice

1. **The AI never writes a booking.** It writes a *proposal*. The human's HTTP request, with their session, cookies and CSRF token, triggers the write.
2. **Every trust boundary re-checks.** Assistant → `proposeBooking` re-checks the slot. Confirm → atomic claim. `Create` → lock plus re-check. Database → exclusion constraint.
3. **One transaction holds everything that must be atomic**: booking, history, event and audit. Everything that may be slow or flaky (notifications, email) happens after commit, through the outbox and the queue, with retries and dedupe keys.
4. **Every step leaves a trace**: request log (`request_id`), `ai_usage_logs`, `ai_tool_calls`, `ai_pending_actions`, `bookings`, `booking_status_history`, `outbox_events`, `jobs`, `notifications`, `email_messages` and `audit_logs`.

## Try it yourself

1. Run the flow in the UI (or with `curl` and a cookie jar), then query each table in "What to notice" point 4 in order. Note the timestamps.
2. Put a breakpoint (Delve) in `booking.Service.Create` and confirm an action. Look at the call stack: which assistant function called it?
3. Stop the workers (`WORKERS_ENABLED=false`, and do not run `cmd/worker`) and confirm a booking. The booking exists, but the outbox row stays undispatched. Start `go run ./cmd/worker` and watch it catch up.
4. Confirm the same action twice quickly from two terminals. Exactly one succeeds.

## Self-check questions

1. At which step does the booking become visible to other transactions, and why not earlier?
2. List every place the requested slot is checked between the customer's message and the committed booking.
3. Why is the notification sent from a background job rather than inside `booking.Service.Create`?
4. What prevents the provider from receiving two notifications if the notification job runs twice?
5. Which middleware would reject the confirm request if a malicious site tried to trigger it with the customer's cookies?
