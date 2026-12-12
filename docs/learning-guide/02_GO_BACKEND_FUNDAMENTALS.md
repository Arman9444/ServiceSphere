# 02 — Go Backend Fundamentals

You already know Go syntax. This chapter covers the Go features that matter most in a *server* that runs for weeks, handles many requests at once and must shut down cleanly. Every example comes from ServiceSphere.

## What problem it solves

A toy program runs once and exits. A backend server must:

- handle thousands of concurrent requests without leaking goroutines,
- stop work when a client disconnects or a deadline passes,
- report errors consistently without leaking internals,
- be testable, so its dependencies can be swapped,
- shut down without losing in-flight work.

Go has a language feature or standard-library tool for each of these needs.

## How ServiceSphere does it

### 1. `context.Context`: cancellation and deadlines

Almost every function that does I/O takes `ctx context.Context` as its first parameter. Here is the signature of the booking service:

```go
func (s *Service) Create(ctx context.Context, p auth.Principal, in CreateInput) (*Booking, error)
```

The `ctx` comes from the HTTP request (`r.Context()`). When the client disconnects, the context is cancelled, and pgx stops waiting for the database. A context can also carry a deadline. The readiness check gives the database 2 seconds:

```go
// internal/server/router.go (readiness)
ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
defer cancel()
```

Sometimes you *don't* want cancellation to propagate. A background job should finish even when shutdown begins, so the job queue detaches it and gives it its own timeout:

```go
// internal/jobs/jobs.go (RunOne)
// The job keeps running even if shutdown starts; it gets its own timeout.
jobCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), reg.timeout)
```

`context.WithoutCancel` keeps the values (such as the request ID) but drops the cancellation. `WithTx` uses the same trick for rollbacks: `tx.Rollback(context.WithoutCancel(ctx))`. A rollback must still run when the request context was cancelled.

### 2. Graceful shutdown

`cmd/api/main.go` shows the full pattern:

```go
// ctx is cancelled on SIGINT/SIGTERM — the start of graceful shutdown.
ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
defer stop()
```

When the signal arrives, the program:

1. calls `srv.Shutdown(shutdownCtx)`, which stops accepting connections and lets in-flight requests finish,
2. calls `stopWorkers()`, which cancels the workers' context,
3. waits on a `sync.WaitGroup` until the workers finish, but no longer than `SHUTDOWN_TIMEOUT` (default 20s):

```go
done := make(chan struct{})
go func() { wg.Wait(); close(done) }()
select {
case <-done:
case <-shutdownCtx.Done():
	log.Warn("workers did not stop before timeout")
}
```

This "wait on a WaitGroup with a timeout" idiom is worth memorising.

The same file also sets server timeouts. A beginner's server usually leaves them out:

```go
srv := &http.Server{
	Addr:              cfg.HTTPAddr,
	Handler:           server.New(a),
	ReadHeaderTimeout: 5 * time.Second,  // slowloris protection
	ReadTimeout:       30 * time.Second, // uploads up to a few MB
	WriteTimeout:      60 * time.Second, // streaming endpoints lift this per request
	IdleTimeout:       120 * time.Second,
	MaxHeaderBytes:    1 << 20,
}
```

Without `ReadHeaderTimeout`, a client can open thousands of connections and send headers one byte at a time (the *slowloris* attack).

### 3. Interfaces for swappable dependencies

Go interfaces are satisfied implicitly. ServiceSphere uses small interfaces wherever there are two implementations, or where tests need a fake:

| Interface | File | Implementations |
|---|---|---|
| `database.DBTX` | `internal/platform/database/database.go` | `*pgxpool.Pool` **and** `pgx.Tx` |
| `cache.Cache` | `internal/platform/cache/cache.go` | Redis, in-memory |
| `ratelimit.Limiter` | `internal/platform/ratelimit/ratelimit.go` | Redis (Lua script), in-memory |
| `pubsub.Broker` | `internal/platform/pubsub/pubsub.go` | Redis, in-memory |
| `llm.Client` | `internal/ai/llm/llm.go` | Gemini, OpenAI |
| `payment.Gateway` | `internal/payment/gateway.go` | Sandbox (built-in test payment provider), Stripe |
| `booking.Refunder` | `internal/booking/service.go` | the payment service |

`DBTX` is the most useful trick in the codebase:

```go
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}
```

A function such as `events.Publish(ctx, db database.DBTX, e Event)` works both with the pool (its own auto-committed statement) and with a transaction (part of a bigger unit of work). The caller decides.

### 4. Errors as values, with a vocabulary

`internal/platform/apperr/apperr.go` defines the error *kinds* the whole application uses:

```go
const (
	KindInternal Kind = iota
	KindValidation
	KindNotFound
	KindConflict
	KindUnauthorized
	KindForbidden
	KindRateLimited
	KindUnavailable
	KindPreconditionFailed
)
```

A service returns, for example, `apperr.Conflict("slot_unavailable", "That time slot is no longer available...")`. The HTTP layer (`httpx.StatusFor`) maps the kind to a status code. As the package comment says, the HTTP layer "never inspects error strings". Unknown errors become a 500 whose details are logged but not shown to clients.

Other error idioms you will see:

- **Wrapping with `%w`**: `fmt.Errorf("commit tx: %w", err)` keeps the original error inside, so `errors.Is` and `errors.As` still work.
- **Sentinel errors**: `pgx.ErrNoRows`, `llm.ErrUnavailable`, `embedding.ErrNoQueryVector`, compared with `errors.Is`.
- **Marker wrappers**: `jobs.Permanent(err)` wraps an error so the job queue knows not to retry it. `jobs.IsPermanent` uses `errors.As` to detect it.

### 5. Generics where they remove real duplication

Cache-aside logic is the same for every type, so it is written once with a type parameter:

```go
// internal/platform/cache/cache.go
func GetJSON[T any](ctx context.Context, c Cache, key string, ttl time.Duration,
	load func(context.Context) (T, error)) (T, error)
```

`catalog.Categories` calls it with `T = []Category`, and the analytics dashboard calls it with `T = *AdminDashboard`. Chapter 08 explains the logic.

### 6. Goroutines, channels and `sync`

- `App.RunWorkers` starts three goroutines and waits on a `sync.WaitGroup`.
- The job queue runs `WORKER_COUNT` worker goroutines (default 4).
- `sync.RWMutex` protects maps that are read often and written rarely, such as the job-handler registry (`q.handlers`) and the event subscriptions (`d.subs`).
- The booking concurrency test (`internal/booking/booking_integration_test.go`) uses a *gate channel*. Twenty goroutines block on `<-gate` and are all released at once by `close(gate)`, which makes the race as fair as possible.

### 7. `embed`: shipping files inside the binary

```go
// migrations/embed.go
//go:embed *.sql
var FS embed.FS
```

The SQL migrations and the knowledge-base Markdown files (`knowledge/embed.go`, `//go:embed docs/*.md`) are compiled into the binary. A deployment never depends on files being present on disk. In the same spirit, `cmd/api/main.go` imports `_ "time/tzdata"` so that `Asia/Dhaka` works even on a minimal container image with no time-zone database.

### 8. Structured logging with `log/slog`

`internal/platform/logger/logger.go` creates a JSON (or text) logger. It also adds a safety net that redacts attributes whose names suggest secrets:

```go
func redact(_ []string, a slog.Attr) slog.Attr {
	switch strings.ToLower(a.Key) {
	case "password", "token", "refresh_token", "access_token", "authorization", "api_key", "secret", "cookie":
		return slog.String(a.Key, "[REDACTED]")
	}
	return a
}
```

Logging is key/value based: `log.Error("create checkout failed", "payment_id", payID, "err", err)`. That makes logs searchable by field instead of by fragile text matching.

### 9. `defer`, `panic` and `recover`

`database.WithTx` guarantees that a transaction is rolled back when the callback returns an error *or panics*:

```go
defer func() {
	if p := recover(); p != nil {
		_ = tx.Rollback(context.WithoutCancel(ctx))
		panic(p)
	}
	if err != nil {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}
}()
```

Note the named return value `(err error)`, which lets the deferred function see the final error. The function re-panics after the rollback, because swallowing a panic would hide a bug. The HTTP `Recover` middleware (`internal/platform/middleware/middleware.go`) then turns that panic into a 500 response.

## Why this design over alternatives

- **Context everywhere** instead of global timeouts: each caller picks the right deadline, and cancellation flows naturally from the client.
- **Small interfaces defined near the consumer** instead of big "service interfaces" for everything: less boilerplate, and only real seams get abstracted.
- **Typed error kinds** instead of returning `(int, error)` status codes from services: services stay HTTP-agnostic, so the job queue and the AI agent can reuse them.
- **Embedding files** instead of reading from disk: no "migration file not found" surprises in production.

## Common mistakes

- **Using `context.Background()` deep in a request path.** You lose cancellation and the request ID. Pass `ctx` down.
- **Forgetting `defer cancel()`** after `context.WithTimeout`. This leaks a timer until the parent context ends.
- **Starting goroutines with no way to stop them.** Every loop in `RunWorkers` exits when its context is cancelled.
- **Comparing error strings** (`err.Error() == "not found"`). Use `errors.Is` or `errors.As`, or `apperr.IsKind`.
- **Logging secrets.** The redact function is a last line of defence, not permission to log a token under another name.
- **Calling `os.Exit` or `log.Fatal` in library code.** Only `main` decides to exit. (`cmd/api/main.go` returns errors from `run()` and exits once.)

## Try it yourself

1. Start the API, then press Ctrl+C. Read the log lines "shutting down" → "workers stopped" → "shutdown complete".
2. In a scratch copy, add `time.Sleep(10 * time.Second)` to a handler, call it with `curl`, and press Ctrl+C during the sleep. Does the request finish?
3. In a scratch copy of the repo, write a small test in `internal/platform/cache` that calls `GetJSON` twice with `NewMemory()` and counts how many times `load` runs. (`internal/` packages can only be imported from inside the module, which is why this has to be a test in the repo.)
4. Find every place that calls `context.WithoutCancel` (`grep -rn WithoutCancel internal`) and explain why each one needs it.

## Self-check questions

1. Why does `database.DBTX` make `events.Publish` easier to use correctly?
2. What does `context.WithoutCancel` keep, and what does it drop?
3. How does an `apperr.Conflict` returned from `booking.Service.Create` become an HTTP 409?
4. Why does `WithTx` re-panic after rolling back?
5. What attack does `ReadHeaderTimeout` defend against?
