# 07 — Booking and Business Logic

## What problem it solves

"Business logic" means the rules that make the product *this* product and not a generic CRUD app:

- When is a provider available?
- Who may accept, cancel or complete a booking, and when?
- How much is refunded if a customer cancels late?
- What happens if a payment arrives after the booking expired?

These rules must be correct, consistent between the web and the AI assistant, and easy to test. ServiceSphere keeps them in `internal/booking` and `internal/payment`, split between **pure functions** (no database, easy to unit-test) and **transactional services**.

## How ServiceSphere does it

### 1. The slot engine: pure time arithmetic

`internal/booking/slots.go` has no SQL at all. A `Schedule` describes one provider:

```go
Schedule{Location, Weekly, Overrides, Busy, Interval, MinNotice, HorizonDays}
```

- `Location`: the provider's time zone (default `Asia/Dhaka`, from `provider_profiles.timezone`).
- `Weekly`: working windows per weekday, for example Monday 09:00–12:00 and 14:00–17:00.
- `Overrides`: days off or special hours for specific dates (`availability_exceptions`).
- `Busy`: existing bookings that hold the slot.
- `Interval`: the slot grid, 15, 30 or 60 minutes (a `CHECK` constraint in the database).
- `MinNotice`: how far ahead a customer must book (default 120 minutes).
- `HorizonDays`: how far into the future bookings are allowed (default 60 days).

`Slots` walks each working window on the grid and keeps the candidates that are late enough, inside the horizon, and not overlapping any busy window:

```go
for _, w := range s.windowsFor(year, month, day) {
	for start := w.Start; !start.Add(duration).After(w.End); start = start.Add(s.Interval) {
		end := start.Add(duration)
		if start.Before(earliest) || !start.Before(horizonEnd) {
			continue
		}
		cand := Window{Start: start, End: end}
		free := true
		for _, b := range s.Busy {
			if cand.overlaps(b) { free = false; break }
		}
		if free { out = append(out, Slot{Start: start, End: end}) }
	}
}
```

`Bookable(start, duration, now)` answers "is this exact start one of the generated slots?". The booking service calls it inside its transaction (chapter 05), so a request for 10:07 on a 30-minute grid is rejected even if nothing else is booked.

`LoadSchedule` in `service.go` is the impure half. It reads `provider_profiles`, `provider_availability`, `availability_exceptions` and the busy bookings (status pending, accepted, confirmed or in progress) and builds a `Schedule`.

**Why this split pays off:** `slots_test.go` tests the tricky time logic with no database at all. It covers windows and durations (a 60-minute service in two 3-hour windows gives 10 starts), busy bookings (a 10:00–11:00 booking blocks 09:30 but **not** 11:00), overrides, notice, horizon, and off-grid starts.

### 2. The booking state machine

A booking moves through statuses. `internal/booking/statemachine.go` writes the rules as **data**, a map from status → next status → allowed actors:

```go
var transitions = map[Status]map[Status][]Actor{
	StatusPending: {
		StatusAccepted:  {ActorProvider},
		StatusRejected:  {ActorProvider},
		StatusCancelled: {ActorCustomer, ActorAdmin},
		StatusExpired:   {ActorSystem},
	},
	StatusAccepted: {
		StatusConfirmed: {ActorSystem}, // only a verified payment confirms a booking
		StatusCancelled: {ActorCustomer, ActorProvider, ActorAdmin},
		StatusExpired:   {ActorSystem},
	},
	StatusConfirmed: {
		StatusInProgress: {ActorProvider},
		StatusCancelled:  {ActorCustomer, ActorProvider, ActorAdmin},
	},
	StatusInProgress: {
		StatusCompleted: {ActorProvider, ActorAdmin},
		StatusDisputed:  {ActorCustomer},
	},
	StatusCompleted: {
		StatusDisputed: {ActorCustomer},
	},
	StatusDisputed: {
		StatusCompleted: {ActorAdmin},
		StatusCancelled: {ActorAdmin},
	},
}
```

```mermaid
stateDiagram-v2
    [*] --> pending: customer books
    pending --> accepted: provider
    pending --> rejected: provider
    pending --> cancelled: customer/admin
    pending --> expired: system
    accepted --> confirmed: system (payment succeeded)
    accepted --> cancelled: customer/provider/admin
    accepted --> expired: system
    confirmed --> in_progress: provider
    confirmed --> cancelled: customer/provider/admin
    in_progress --> completed: provider/admin
    in_progress --> disputed: customer
    completed --> disputed: customer
    disputed --> completed: admin
    disputed --> cancelled: admin
```

`CanTransition(from, to, actor)` is one line: `slices.Contains(transitions[from][to], actor)`. `AllowedNext` lists the moves an actor can make, and the API returns them as `allowed_actions`, so the frontend shows only valid buttons. The server still re-checks every move.

`Service.Transition` adds rules the map cannot express:

- Cancelling goes through `Cancel` (refund logic), and disputing goes through its own endpoint.
- **Nobody can manually move a booking to `confirmed`**: "Bookings are confirmed automatically when payment succeeds." Only `SystemTransition`, called by the payment module, can do it.
- A provider can start a job at most 2 hours before its scheduled time.

Every successful transition (`applyTransition`) updates the status and its timestamp column (`accepted_at`, `confirmed_at`, ...), inserts a `booking_status_history` row, publishes a `booking.status_changed` event and writes an audit row, all in the same transaction.

### 3. Money: fees and refunds without floats

When a booking is created, the platform fee is fixed in **basis points** (`PLATFORM_FEE_BPS`, default 1000 = 10%):

```go
fee := si.PriceCents * int64(s.feeBps) / 10_000
```

The booking stores a *snapshot* of the price, fee, currency and service title. If the provider later changes the price, existing bookings are unaffected.

The cancellation policy is a pure function:

```go
func CancellationRefund(status Status, actor Actor, startsAt, now time.Time) RefundDecision {
	if status != StatusConfirmed {
		return RefundDecision{Percent: 0, Policy: "no_payment_captured"}
	}
	switch actor {
	case ActorProvider:
		return RefundDecision{Percent: 100, Policy: "provider_cancelled"}
	case ActorAdmin:
		return RefundDecision{Percent: 100, Policy: "admin_cancelled"}
	}
	if startsAt.Sub(now) >= 24*time.Hour {
		return RefundDecision{Percent: 100, Policy: "customer_cancelled_24h_plus"}
	}
	return RefundDecision{Percent: 50, Policy: "customer_cancelled_late"}
}
```

`RefundAmount` converts a percentage with integer maths: `paidCents * int64(percent) / 100`. The same policy text appears in `knowledge/docs/cancellation-refund-policy.md`, which the RAG assistant quotes (chapter 11). The API test `TestKnowledgeAnswersAreCitedAndScopedByRole` checks that the answer to "less than 24 hours" mentions 50%.

`Cancel` locks the booking, checks the state machine, requires a reason when a *provider* cancels, and then, **in the same transaction**, calls `refunder.RefundForBooking`. The payment module records an approved refund and enqueues a `payment.process_refund` job. The money moves later in a background job, but the *decision* is committed atomically with the cancellation.

### 4. The payment flow

```mermaid
sequenceDiagram
    participant C as Customer
    participant API as Payment service
    participant PSP as Gateway (sandbox or Stripe)
    participant Q as Job queue
    C->>API: POST /bookings/{id}/payments (Idempotency-Key)
    API->>API: tx: booking must be 'accepted' and yours; INSERT payment 'pending'
    API->>PSP: CreateCheckout (outside the tx)
    API-->>C: checkout_url
    C->>PSP: pays
    PSP->>API: POST /webhooks/payments/{gateway} (signed)
    API->>API: verify HMAC, dedupe webhook_events
    API->>API: tx: payment → succeeded, outbox payment.succeeded, booking → confirmed (SystemTransition)
    Note over Q: every 10 min: payment.reconcile asks the PSP about payments pending > 10 min
```

Key rules in `internal/payment/service.go`:

- Only an `accepted` booking can be paid (`not_payable` otherwise), and only by its customer (404 otherwise).
- An open checkout is **resumed** instead of creating a second payment. A partial unique index also allows only one live payment per booking.
- **Late payment:** if the payment succeeds but the booking can no longer be confirmed (it expired or was cancelled meanwhile), `applyOutcome` automatically creates a full refund (`late_payment_auto_refund`). The customer is never charged for nothing.
- **Reconciliation:** webhooks can be lost, so `ReconcileJob` asks the gateway about payments that have been pending for more than 10 minutes, and marks them `abandoned` after 24 hours.

The **sandbox gateway** is a payment provider built into the repo (ADR-017). It lets the whole flow run locally with signed webhooks. `SandboxComplete` enqueues the webhook delivery as a job, "exactly like a real gateway". The API test `TestPaidBookingDisputeAndRefund` walks the full money path: book → accept → checkout → signed webhook → confirmed → dispute → admin decides a 50% refund → refund job pays it out.

### 5. Expiry: the system as an actor

Requests that nobody acts on must not block a provider's calendar forever. The scheduler runs `booking.expire` every 5 minutes, which calls `ExpireStale`:

```sql
SELECT id FROM bookings
WHERE (status = 'pending' AND (created_at < now() - interval '24 hours' OR starts_at < now() + interval '30 minutes'))
   OR (status = 'accepted' AND (accepted_at < now() - interval '24 hours' OR starts_at < now()))
LIMIT 500
```

Each candidate is then locked and re-checked with `CanTransition(..., ActorSystem)`, because a provider might have accepted it in the meantime ("changed concurrently"). Expired bookings free their slot, because the overlap constraint only covers active statuses.

### 6. Rescheduling

`Reschedule` is customer-only. It works for pending, accepted or confirmed bookings, and a confirmed booking must be at least 24 hours away. It locks the provider, builds the schedule **excluding the booking itself** (otherwise the booking would block its own move), validates the new start and updates it. An exclusion violation again becomes a 409.

## Why this design over alternatives

- **State machine as a data map** instead of `if/else` chains spread across handlers: one place to read, one place to test (`TestStateMachine`), and the frontend gets `allowed_actions` for free.
- **Pure slot engine** instead of computing slots in SQL: time-zone and grid logic is far easier to test in Go. SQL is still the final guard against overlaps.
- **Snapshotting price and title on the booking**: historical bookings and invoices stay correct when listings change.
- **Payment confirmation only via the system actor**: a bug in the provider UI, or a malicious request, cannot mark an unpaid booking as confirmed.

## Common mistakes

- **Computing slots in the server's local time zone.** Always use the provider's `time.Location`. The `time/tzdata` import makes this work even in minimal containers.
- **Using a closed interval `[start, end]`**, so back-to-back bookings conflict. Use half-open `[start, end)`.
- **Letting the client send the price or the fee.**
- **Refunding outside the cancellation transaction.** A crash between the two steps leaves a cancelled booking with no refund record.
- **Forgetting the "system" actor**, which leaves expiry and payment confirmation with nobody allowed to perform them.

## Try it yourself

1. Run the pure tests: `go test ./internal/booking -run 'TestSlots|TestStateMachine|TestCancellationPolicy' -v`. These need no database.
2. Add a test case to `TestCancellationPolicy` for a customer cancelling exactly 24 hours before the start. Which policy applies, and why (`>=`)?
3. Change a provider's `slot_interval_minutes` from 30 to 60 in the database and compare `GET /services/{id}/slots?date=...` before and after.
4. Using the sandbox gateway, pay for an accepted booking and watch the booking change to `confirmed` once the webhook job has run.

## Self-check questions

1. Why is `slots.go` free of SQL, and what does that make easier?
2. Which actor may move a booking from `accepted` to `confirmed`, and why only that actor?
3. A customer cancels a confirmed booking 10 hours before the start. What percentage is refunded and which policy name is recorded?
4. What happens when a payment webhook arrives for a booking that has already expired?
5. Why does `ExpireStale` re-check `CanTransition` after locking each booking?
