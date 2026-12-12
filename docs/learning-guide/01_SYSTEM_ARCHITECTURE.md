# 01 — System Architecture

## What problem it solves

Architecture decides where code lives and how its pieces talk to each other. A good architecture lets you:

- find the code for a feature quickly,
- change one feature without breaking five others,
- test business rules without starting the whole world,
- run and debug the system with a small team.

A bad architecture usually shows up as a "big ball of mud", where every file imports every other file. It can also show up as a premature microservices setup, where one booking needs six network calls and a distributed transaction.

## How ServiceSphere does it

### 1. A modular monolith

ServiceSphere is **one Go binary with one PostgreSQL database**. Inside, it is split into *modules*: `auth`, `catalog`, `booking`, `payment`, `review`, `notification`, `search`, `ai/...` and so on. Each module owns its tables and exposes a Go API (a `Service` type with methods). See ADR-001 "Modular monolith instead of microservices" and ADR-002 "Package-by-feature layout" in `docs/architecture/DECISIONS.md`.

```mermaid
flowchart TB
    subgraph Binary["cmd/api (one process)"]
        R[server: router + middleware]
        subgraph Modules
            AU[auth] --- US[user]
            CA[catalog] --- PR[provider]
            BO[booking] --- PA[payment]
            NO[notification] --- RV[review]
            SE[search] --- RE[recommendation]
            AI[ai/assistant, ai/rag, ...]
        end
        PL["platform: database, cache, ratelimit,<br/>pubsub, httpx, apperr, logger"]
        W["workers: job queue, outbox dispatcher, scheduler"]
    end
    R --> Modules
    Modules --> PL
    W --> Modules
    PL --> DB[(PostgreSQL)]
    PL -.-> RD[(Redis, optional)]
```

The `platform` packages (`internal/platform/...`) know nothing about bookings or users. They are reusable infrastructure. Feature modules depend on `platform`, never the other way around.

### 2. Layers inside a module

Most modules follow the same three layers:

```mermaid
flowchart LR
    H["handler.go<br/>HTTP in/out"] --> S["service.go<br/>business rules + transactions"] --> D["SQL via pgx<br/>(sometimes repository.go)"]
```

For example, `internal/booking/handler.go` only decodes JSON, calls the service and writes the response:

```go
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in CreateInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	b, err := h.svc.Create(r.Context(), p, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, b)
}
```

All the real rules live in `Service.Create` in `internal/booking/service.go`: who may book, whether the slot is free, the platform fee, the history row and the event. That separation means the same rule works whether the booking comes from the web form or from the AI assistant (`internal/ai/assistant/assistant.go` calls `Bookings.Create` with `Source: "assistant"`).

Not every module has the same files. `auth` has a separate `repository.go` that holds its SQL. `booking` writes SQL directly inside `service.go`. The layering is a convention, not a rule enforced by tooling.

### 3. The composition root: `internal/app`

Somebody has to create the database pool, the cache and every service, and hand them to each other. In ServiceSphere that is done in exactly one place, `internal/app/app.go`. The package comment says:

> Package app is the composition root: it builds every dependency exactly once and wires modules together ("manual dependency injection"). Nothing else in the codebase constructs infrastructure — that keeps modules testable.

`app.New` does the following, in order:

1. Connect to PostgreSQL (`database.Connect`) and run embedded migrations (`database.Migrate`).
2. Connect to Redis if `REDIS_URL` is set. Otherwise it logs a warning and uses in-memory implementations.
3. Create storage, the mailer (SMTP or a log-only mailer), the job queue (`jobs.NewQueue`) and the event dispatcher (`events.NewDispatcher`).
4. Build the auth, user, provider, catalog, booking, payment and notification services.
5. Call `buildModules` (in `internal/app/modules.go`) to create the search, recommendation, review, knowledge (RAG), support, analytics, assistant, fraud and ops services.
6. Call `registerJobs` to tell the queue which function handles which job kind, and to tell the dispatcher which job kinds subscribe to which events.

There is no dependency-injection framework, just constructors and struct fields. One interesting detail is how an import cycle is avoided. The booking module needs to trigger refunds when a paid booking is cancelled, but the payment module already imports booking. So booking declares a small interface, and the app plugs payment in:

```go
// internal/booking/service.go
// SetRefunder injects the payment module (avoids an import cycle).
func (s *Service) SetRefunder(r Refunder) { s.refunder = r }

// internal/app/app.go
a.Bookings.SetRefunder(a.Payments)
```

This is the classic Go answer to "A needs B and B needs A": the consumer defines the interface it needs.

### 4. The router: `internal/server`

`internal/server/router.go` builds the HTTP routes and the middleware chain (chapter 03). It groups routes by who may call them: public, authenticated, customer-only, provider-only (`/provider/...`) and admin-only (`/admin/...`).

### 5. Processes: API and workers

`cmd/api/main.go` starts the HTTP server. When `WORKERS_ENABLED=true` (the default), it also starts the background workers in the same process. `cmd/worker/main.go` starts *only* the workers. In production you can run them separately: the Docker Compose file sets `WORKERS_ENABLED: "false"` on the `api` service and runs a separate `worker` service (chapter 15).

`App.RunWorkers` in `internal/app/app.go` starts three loops:

```go
go func() { defer wg.Done(); a.Queue.Run(ctx, max(a.Cfg.WorkerCount, 1)) }()
go func() { defer wg.Done(); a.Dispatcher.Run(ctx) }()
go func() { defer wg.Done(); jobs.NewScheduler(a.Pool, a.Log, a.periodicTasks()...).Run(ctx) }()
```

- **Queue**: runs jobs such as sending email, processing refunds and computing embeddings.
- **Dispatcher**: moves domain events from the `outbox_events` table into jobs.
- **Scheduler**: enqueues periodic jobs, for example expiring stale bookings every 5 minutes.

### 6. The two big flows

**Synchronous request flow** (the user waits for the answer):

```mermaid
sequenceDiagram
    participant B as Browser
    participant N as Next.js
    participant M as Middleware chain
    participant H as Handler
    participant S as Service
    participant DB as PostgreSQL
    B->>N: POST /api/v1/bookings
    N->>M: rewrite to Go API
    M->>M: request id, logging, CORS, body limit, rate limit, auth, CSRF
    M->>H: authenticated request
    H->>S: Create(ctx, principal, input)
    S->>DB: BEGIN; lock; check; INSERT booking; INSERT outbox event; COMMIT
    S-->>H: booking
    H-->>B: 201 {"data": {...}}
```

**Asynchronous flow** (work that happens after the response):

```mermaid
sequenceDiagram
    participant DB as PostgreSQL
    participant D as Outbox dispatcher
    participant Q as Job queue workers
    participant N as notification module
    DB-->>D: outbox_events row (dispatched_at IS NULL)
    D->>DB: INSERT jobs (one per subscriber), mark event dispatched
    Q->>DB: claim job (FOR UPDATE SKIP LOCKED)
    Q->>N: FromEventJob
    N->>DB: INSERT notification (deduplicated)
    N-->>N: publish to SSE stream; enqueue email job
```

Chapter 09 explains why this split matters: the booking is committed even if email is down.

## Why this design over alternatives

| Alternative | Why not here |
|---|---|
| **Microservices** (booking service, payment service, ...) | A booking that also writes history, an audit row and an event would need distributed transactions or sagas. A small team would spend its time on deployment and network failures instead of features. A modular monolith keeps the module boundaries, so a module could be extracted later if it is ever needed. |
| **Package-by-layer** (`controllers/`, `services/`, `models/`) | To change "booking", you would touch four folders. Package-by-feature keeps everything about bookings in `internal/booking/`. |
| **A DI framework** (wire, fx, dig) | Manual wiring in one file is easy to read and debug, and the compiler checks it. |
| **A web framework** (Gin, Echo, Fiber) | ADR-003: `chi` is a thin router compatible with `net/http`, so every handler is a plain `http.HandlerFunc` and every middleware is a plain `func(http.Handler) http.Handler`. |
| **An ORM** | ADR-004: hand-written SQL lets the project use PostgreSQL features directly (exclusion constraints, `SKIP LOCKED`, `tsvector`, trigram similarity). |

## Common mistakes

- **Putting business rules in handlers.** If the AI assistant had to copy the handler's checks, the two paths would drift apart. Keep handlers thin.
- **Modules reaching into each other's tables "just this once".** This creates hidden coupling. When you must, go through the other module's service. (ServiceSphere is pragmatic: some read queries join across tables, for example the notification module reads `bookings`. Writes go through the owning module.)
- **Constructing infrastructure inside a module**, such as calling `pgxpool.New` inside `booking`. Then you cannot test the module with a test database or swap Redis for memory.
- **Circular imports.** Go refuses to compile them. Solve them with a small interface owned by the consumer (`Refunder`), not by merging packages.

## Try it yourself

1. Open `internal/app/app.go` and draw the dependency graph of `New` on paper. Which services need the cache? Which need the job queue?
2. Run `go list -deps ./internal/booking | grep internal` and check that booking does not import payment.
3. Temporarily make `booking` import `payment` (do this only in a scratch copy) and see the compiler's "import cycle not allowed" error.
4. In `internal/server/router.go`, find the line that mounts `POST /bookings` and list every middleware that runs before `bookH.Create`.

## Self-check questions

1. What is a "composition root" and which file is it in ServiceSphere?
2. Why does `booking.Service` have a `SetRefunder` method instead of importing the payment package?
3. Name the three loops started by `App.RunWorkers` and what each one does.
4. Give two reasons the project chose a modular monolith over microservices.
5. If you add a new feature "coupons", which folders and files would you create, and where would you wire it in?
