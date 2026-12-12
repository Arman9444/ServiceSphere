# 03 — HTTP and REST API

## What problem it solves

The frontend, mobile apps, payment providers sending webhooks and your own tests all need **one predictable way** to talk to the backend:

- Which URL does what? (`POST /api/v1/bookings` creates a booking.)
- What shape does a success look like? What shape does an error look like?
- Which status code means what?
- What runs *before* your handler: logging, auth, limits?

REST is the convention most teams use for these answers. Resources are nouns in the URL (`/bookings/{id}`), HTTP methods are verbs (`GET`, `POST`, `PATCH`, `DELETE`), and status codes carry the outcome.

## How ServiceSphere does it

### 1. The router and route groups

`internal/server/router.go` uses `chi`. Each route group adds the middleware it needs. Here is a trimmed version:

```go
r.Route("/api/v1", func(r chi.Router) {
	r.Use(middleware.DrainBody)
	r.Use(middleware.BodyLimit(6 << 20)) // JSON is further limited to 1 MiB by httpx.Decode
	r.Use(limit("global", 600, time.Minute))
	r.Use(a.AuthMW.Optional)
	r.Use(auth.CSRF)

	r.Route("/auth", func(r chi.Router) {
		r.With(limit("auth", 30, time.Minute)).Group(authH.PublicRoutes)
		r.With(requireAuth).Group(authH.PrivateRoutes)
	})
	// ... public routes ...

	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Route("/bookings", func(r chi.Router) {
			r.With(customerOnly, idempotency.Middleware(a.Pool), limit("booking_create", 30, time.Minute)).Post("/", bookH.Create)
			bookH.Routes(r)
			// ...
		})
		r.With(providerOnly).Route("/provider", ...)
		r.With(adminOnly).Route("/admin", ...)
	})
})
```

Each module exposes route-registration methods such as `PublicRoutes`, `Routes` and `AdminRoutes`, and the router decides *where* to mount them. The routes for the newer modules (search, reviews, AI, fraud, ops) are mounted in `internal/server/modules.go`.

### 2. The middleware chain, in order

Middleware is a function `func(http.Handler) http.Handler` that wraps the next handler. Order matters. ServiceSphere's order is:

```mermaid
flowchart TB
    A[RequestID] --> B["ClientMeta (IP, user agent)"] --> C["Logger"] --> D["Recover (panic → 500)"] --> E[SecurityHeaders] --> F[CORS]
    F --> G{"/api/v1 ?"}
    G -->|yes| H[DrainBody] --> I["BodyLimit 6 MiB"] --> J["RateLimit global 600/min per IP"] --> K["AuthMW.Optional"] --> L["CSRF"]
    L --> M["route-specific: requireAuth, RequireRole, Idempotency, extra RateLimit"] --> N[Handler]
```

What each one does (all in `internal/platform/middleware/middleware.go` unless noted):

| Middleware | Purpose |
|---|---|
| `chimw.RequestID` | Gives every request an ID. It is returned in error bodies and logged, so a user's error can be matched to a log line. |
| `ClientMeta(trustProxy)` | Records the client IP and user agent in the context. It trusts `X-Real-IP`/`X-Forwarded-For` **only** when `TRUST_PROXY` is set, because otherwise anyone could fake their IP and dodge rate limits. |
| `Logger` | One structured log line per request (method, path, status, bytes, duration). 5xx logs at error level, 4xx at warn, and health checks at debug. |
| `Recover` | Turns a panic into a 500 instead of crashing the process. |
| `SecurityHeaders` | `nosniff`, `X-Frame-Options: DENY`, a strict `Content-Security-Policy` (`default-src 'none'`) for JSON responses, and HSTS in production. |
| `CORS` | Allows credentialed cross-origin requests only from the `CORS_ORIGINS` allow-list. |
| `DrainBody` | Discards any unread body (up to 64 KiB) after the handler runs. The code comment explains why: on some OSes (notably Windows), unread bytes can cause a TCP reset that destroys the response. |
| `BodyLimit` | Rejects requests with bodies over 6 MiB (`http.MaxBytesReader`). |
| `RateLimit` | Fixed-window limits (chapter 08). Sets `X-RateLimit-Limit`, `X-RateLimit-Remaining` and `Retry-After`. |
| `AuthMW.Optional` (`internal/auth/middleware.go`) | If a valid token is present, attaches the user (the *principal*) to the context. If not, it continues anonymously. |
| `auth.CSRF` | Double-submit CSRF check for cookie-authenticated writes (chapter 06). |

Notice that **auth runs before CSRF**, and **rate limiting runs before auth**, so a flood of bad tokens is still rate limited.

### 3. A consistent JSON envelope

`internal/platform/httpx/httpx.go` writes every response:

```json
// success
{"data": {"id": "...", "reference": "SS-ABC123", "status": "pending"}}

// paginated list
{"data": [ ... ], "meta": {"page": 1, "page_size": 20, "total": 57}}

// error
{"error": {"code": "slot_unavailable",
           "message": "That time slot is no longer available. Please pick another time.",
           "request_id": "..."}}
```

The `code` is stable and machine-readable, so the frontend can switch on it. The `message` is safe to show users. Validation errors add `fields`: `{"email": "is required"}`.

### 4. Status codes come from error kinds

Services never set status codes. They return `apperr` errors, and `httpx.StatusFor` maps them:

| `apperr` kind | HTTP status | Example in ServiceSphere |
|---|---|---|
| Validation | 422 | Missing `service_id`, unknown JSON field |
| NotFound | 404 | Booking that does not exist **or that you may not see** |
| Conflict | 409 | `slot_unavailable`, `action_already_confirmed`, `not_payable` |
| Unauthorized | 401 | Missing or expired token |
| Forbidden | 403 | `csrf_failed`, customer calling `/admin/...` |
| RateLimited | 429 | Too many requests |
| Unavailable | 503 | Payment gateway down |
| PreconditionFailed | 412 | — |
| anything else | 500 | The details are logged and never returned |

ServiceSphere returns **404, not 403**, when you ask for someone else's booking or conversation. A 403 would confirm that the resource exists.

### 5. Strict JSON decoding

`httpx.Decode` is stricter than a plain `json.Unmarshal`:

```go
r.Body = http.MaxBytesReader(w, r.Body, MaxJSONBody) // 1 MiB
dec := json.NewDecoder(r.Body)
dec.DisallowUnknownFields()
```

It also rejects a non-JSON `Content-Type`, an empty body, and a body with two JSON objects. It turns decode errors into friendly 422s, for example `{"service_idd": "is not a recognised field"}`. Rejecting unknown fields catches typos early and also blocks "mass assignment" tricks, such as sending `"role": "admin"` to a profile endpoint.

### 6. Pagination with hard caps

`httpx.ParsePagination` reads `?page=&page_size=`, caps `page_size` at 100 and `page` at 10,000 (ADR-015 "Offset pagination with hard caps"). Without caps, one request asking for a million rows could hurt the database.

### 7. Idempotency for "create" endpoints

`POST /bookings` and `POST /bookings/{id}/payments` accept an `Idempotency-Key` header. If the network drops after the server created the booking, the client can retry with the same key and get the *same* response back instead of a second booking. Chapter 05 explains how `internal/platform/idempotency/idempotency.go` does it.

### 8. Streaming responses (Server-Sent Events)

Two endpoints stream data:

- `GET /api/v1/me/notifications/stream` (`internal/notification/notification.go`) pushes new notifications live.
- `POST /api/v1/assistant/conversations/{id}/messages` with `Accept: text/event-stream` (`internal/ai/assistant/handler.go`) streams the assistant's reply token by token.

SSE is just a long HTTP response with lines like:

```
event: notification
data: {"id":"...","title":"Booking accepted", ...}

```

The notification stream removes the server's write deadline for that one request (`http.NewResponseController(w).SetWriteDeadline(time.Time{})`) and sends a `: ping` comment every 25 seconds to keep proxies from closing the connection. The assistant extends its deadline to 3 minutes instead.

### 9. Health and readiness

- `GET /healthz` returns 200 as long as the process is running (*liveness*).
- `GET /readyz` pings the database and Redis (if configured) with a 2-second timeout and returns 503 if one fails (*readiness*). A load balancer should stop sending traffic to an instance that is not ready.

### 10. API documentation

`docs/api/API_CONTRACT.md` is the human-readable contract between the API and the frontend. It lists the conventions above and every endpoint.

The machine-readable version is `api/openapi.yaml`, together with a Postman collection in `api/postman_collection.json`. The server serves the spec at `/api/openapi.yaml` and a Swagger UI at `/api/docs` (`internal/server/docs.go`).

Both files are **generated, not hand-written**. `internal/server/openapi_test.go` (`TestOpenAPI`) builds the real app, walks the live chi router with `chi.Walk`, and matches every route against a `catalogue` of summaries in the test. It takes request and response shapes from the real Go types by reflection, and writes the files:

```bash
UPDATE_OPENAPI=1 TEST_DATABASE_URL=... go test ./internal/server -run TestOpenAPI
```

Without `UPDATE_OPENAPI`, the same test *fails* if any registered route is undocumented or the committed spec is stale. That is how the docs are kept from drifting away from the code. This is a useful pattern to copy: make documentation drift a failing test.

## Why this design over alternatives

- **One envelope for everything** means the frontend has one fetch wrapper and one error handler. The alternative, where each endpoint invents its own shape, causes bugs on every screen.
- **Error kinds instead of status codes in services** let the same `booking.Service.Create` be called from HTTP, from the AI assistant and from tests.
- **chi instead of a framework** (ADR-003): every handler is a plain `http.HandlerFunc`, so standard-library tools like `httptest` work directly.
- **Offset pagination** is simpler than cursor pagination and fine for admin tables with caps. The trade-off: deep pages get slower, and rows can shift between pages when new data arrives.
- **SSE instead of WebSockets** for notifications: the data only flows server → browser, SSE works over plain HTTP, and browsers reconnect automatically (the stream sends `retry: 5000`).

## Common mistakes

- **Writing the status code after the body.** `w.WriteHeader` must come before `w.Write`. `httpx.JSON` does it in the right order.
- **Trusting `X-Forwarded-For` blindly.** It is a client-controlled header unless a proxy you control sets it.
- **Returning internal error text** (`pq: duplicate key value violates...`). It leaks schema details. `httpx.Error` logs the cause and returns a generic 500.
- **Forgetting to `return` after writing an error.** The handler would then write a second response.
- **Putting auth checks only in the frontend.** The API contract says it plainly: "The server enforces every rule; the UI hides what a role cannot do but never relies on that."
- **Using 403 for "not yours".** That leaks that the resource exists. Use 404.

## Try it yourself

```bash
# 1. Strict decoding: send an unknown field
curl -i -X POST localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' -d '{"email":"a@b.c","password":"x","foo":1}'

# 2. Watch the rate-limit headers
curl -i localhost:8080/api/v1/meta | grep -i ratelimit

# 3. Ask the knowledge base (public, limited to 20/min per user or IP)
curl -s -X POST localhost:8080/api/v1/knowledge/ask \
  -H 'Content-Type: application/json' -d '{"question":"How do refunds work?"}'
```

4. Look at the response headers of any API call and find the `Content-Security-Policy` header. Then trigger an error (for example a 404) and find the `request_id` in the JSON error body. Search the API log for the same ID. (The request ID is returned in error bodies, not as a response header.)
5. Run the API tests' role table (`TestRoleChecksAreEnforcedByTheServer` in `internal/server/server_test.go`) and read which status each role gets for each URL.

## Self-check questions

1. Why does `RateLimit` run before `AuthMW.Optional` in the chain?
2. What is the difference between `/healthz` and `/readyz`, and who uses each?
3. Why does ServiceSphere return 404 instead of 403 for another user's booking?
4. What does `DisallowUnknownFields` protect against?
5. When would you choose SSE over WebSockets?
