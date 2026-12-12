# 08 — Redis and Caching

## What problem it solves

Some questions are asked far more often than their answers change:

- "Is this session still active?" is asked on **every** authenticated request.
- "List all categories with service counts" is asked on most page loads.
- "Admin dashboard numbers" run expensive aggregate queries.

Asking PostgreSQL every time wastes database capacity. A **cache** keeps recent answers in fast memory for a short time.

Separately, several API instances need to **share state** that does not belong in the main database:

- rate-limit counters ("how many requests did this IP make this minute?"),
- real-time messages ("user X has a new notification": a worker creates it, but the user's SSE stream may be connected to a different API instance).

**Redis** is an in-memory data store that is good at all three jobs. In ServiceSphere it is **optional**.

## How ServiceSphere does it

### 1. Optional Redis with in-memory fallbacks

`internal/app/app.go` picks implementations at start-up. When `REDIS_URL` is empty, it logs:

```
REDIS_URL not set: using in-memory cache, rate limiter and pub/sub (single instance only)
```

Each concern is an interface with two implementations:

| Concern | Interface | Redis implementation | Memory implementation |
|---|---|---|---|
| Cache | `cache.Cache` (`Get`, `Set`, `Delete`, `DeletePrefix`, `Name`) | `cache.NewRedis` | `cache.NewMemory` (cleans up expired entries opportunistically above 10,000 items) |
| Rate limiting | `ratelimit.Limiter` (`Allow`) | Lua script | `ratelimit.NewMemory` (cleans up above 50,000 windows) |
| Pub/sub | `pubsub.Broker` (`Publish`, `Subscribe`) | Redis PUBLISH/SUBSCRIBE | in-process fan-out |

The memory versions are correct for **one** API instance. With two instances behind a load balancer, each would have its own counters and its own subscribers. The log message warns about exactly that.

The Docker Compose stack always runs Redis (chapter 15). Its server is started with `--save "" --appendonly no`, meaning no persistence: everything in Redis can be rebuilt or safely lost.

### 2. Cache-aside with `GetJSON`

`internal/platform/cache/cache.go`:

```go
func GetJSON[T any](ctx context.Context, c Cache, key string, ttl time.Duration, load func(context.Context) (T, error)) (T, error) {
	var zero T
	if c != nil {
		if raw, ok, err := c.Get(ctx, key); err == nil && ok {
			var v T
			if json.Unmarshal(raw, &v) == nil {
				return v, nil
			}
		}
	}
	v, err := load(ctx)
	if err != nil {
		return zero, err
	}
	if c != nil {
		if raw, err := json.Marshal(v); err == nil {
			_ = c.Set(ctx, key, raw, ttl)
		}
	}
	return v, nil
}
```

This is the **cache-aside** (lazy-loading) pattern:

```mermaid
flowchart LR
    A[Request] --> B{In cache?}
    B -->|hit| C[Return cached value]
    B -->|miss or error| D[Load from PostgreSQL] --> E[Store in cache with TTL] --> F[Return value]
```

Notice what happens on errors: if the cache is down or holds garbage, `GetJSON` just loads from the database. **A cache failure never fails the request.** The cache is an optimisation, not a source of truth.

Where it is used:

| Call site | Key | TTL |
|---|---|---|
| `catalog.Service.Categories` | `catalog:categories:v1` | 10 min |
| analytics admin dashboard (`internal/analytics/service.go`) | `analytics:admin:v1` | 1 min |
| analytics platform forecast | `analytics:forecast:<horizon>` | 10 min |
| review insights (`internal/review/review.go`) | `review:insights:<provider>:<review count>:<last update>` | 10 min |

### 3. Invalidation: the hard part

> "There are only two hard things in Computer Science: cache invalidation and naming things."

ServiceSphere uses two simple strategies:

1. **Delete on write.** Whenever a category or a service changes in a way that affects the counts, `catalog` calls `s.cache.Delete(ctx, categoriesCacheKey)`. The next read reloads it.
2. **Short TTLs** where exact freshness does not matter. A dashboard that is up to one minute old is fine.

A third, clever strategy appears in review insights: **put the data's version in the key.** The key includes the provider's review count and the time of the latest review update. When a new review arrives, the key changes, so the old entry is never read again and expires on its own. No explicit delete is needed.

The `:v1` suffix in the other keys is a cheap **versioning** trick of the same kind. If the cached struct's shape changes in a new release, bump it to `:v2` and old entries are simply never read again.

### 4. Caching security decisions (carefully)

`auth.Service.SessionActive` caches "is session X active?" for 60 seconds:

```go
key := "sess:" + sid.String()
if raw, ok, err := s.cache.Get(ctx, key); err == nil && ok {
	return string(raw) == "1", nil
}
ok, err := s.repo.SessionValid(ctx, s.pool, sid)
...
_ = s.cache.Set(ctx, key, []byte(val), 60*time.Second)
```

It caches **both** answers ("1" and "0"), so even a flood of requests with a revoked session costs one query per minute. When a session is revoked (logout, logout-all, password change, refresh-token reuse), `forgetSessions` **deletes** the key immediately. With Redis, that deletion is visible to every instance. With the memory cache, another instance could keep its stale "1" for up to 60 seconds. That is an accepted trade-off for a single-instance setup.

### 5. Rate limiting: fixed window with a Lua script

`internal/platform/ratelimit/ratelimit.go` counts requests per key per time window:

```lua
local current = redis.call("INCR", KEYS[1])
if current == 1 then
  redis.call("PEXPIRE", KEYS[1], ARGV[1])
end
local ttl = redis.call("PTTL", KEYS[1])
return {current, ttl}
```

The key is `rl:<name>:<key>:<window number>`, for example `rl:global:ip:1.2.3.4:29012345`. The Lua script runs **atomically** inside Redis. As the code comment says, this means "a crash between them cannot leave a counter without an expiry (which would block the key forever)."

**Fail open:** if Redis is unreachable, `Allow` returns `Allowed: true` together with the error, and the middleware logs a warning. A Redis outage must not take down the whole API. The opposite choice (fail closed) would be right for, say, a login limiter at a bank. It is a deliberate decision.

The limits configured in the router:

| Name | Limit | Keyed by | Where |
|---|---|---|---|
| `global` | 600 / min | IP | all of `/api/v1` |
| `auth` | 30 / min | IP | public auth routes (login, register, ...) |
| `booking_create` | 30 / min | IP | `POST /bookings` |
| `knowledge_ask` | 20 / min | user, or IP when anonymous | `POST /knowledge/ask` |
| `assistant_message` | 20 / min | user or IP | assistant messages |
| `insights_ask` | 15 / min | user or IP | provider business insights |
| `service_description` | 10 / min | user or IP | AI description generator |
| `review_insights` | 30 / min | user or IP | public `GET /providers/{id}/review-insights` (on a cache miss it runs the review summariser, which can call an LLM) |
| `support_write` | 10 / min | user or IP | **writes only** on the support routes: creating a ticket (which runs AI triage), adding a message, responding to a dispute. Reads pass through. |

`support_write` is wrapped in a small helper, `writesOnly`, that applies the limiter only to non-GET/HEAD requests: "Creating a ticket runs AI triage (and messages may later), so writes are limited per user; reading tickets is not."

AI routes are keyed **by user when logged in** (`byUserOrIP` in `internal/server/modules.go`), "so users behind one shared IP (an office, a mobile carrier NAT) do not block each other." The API test `TestAIRateLimit` sends 25 questions and expects a 429 no earlier than the 21st.

#### Fixed window vs sliding window vs token bucket

The package comment admits the weakness of the fixed window: "up to 2x burst at window edges". Here is how the three common algorithms compare:

| Algorithm | How it works | Pros | Cons |
|---|---|---|---|
| **Fixed window** (used here) | One counter per key per window (e.g. per minute); reset when the window ends | One `INCR` per request; tiny memory | A client can send `limit` requests at 12:00:59 and `limit` more at 12:01:00, so up to 2× in a short burst |
| **Sliding window log** | Store a timestamp per request; count those in the last N seconds | Exact | Memory grows with traffic (one entry per request) |
| **Sliding window counter** | Weighted mix of the current and previous fixed windows | Smooths the edge burst; still cheap | Approximate; slightly more maths |
| **Token bucket** | A bucket refills at rate *r* up to capacity *b*; each request takes a token | Allows controlled bursts and enforces an average rate; standard for APIs | Needs two values per key (tokens, last refill) and an atomic update |

For abuse protection on an API like this, the fixed window is "good enough" and the cheapest. If you need smooth traffic shaping, for example calling a paid upstream API at an exact rate, use a token bucket. Exercise M4 in chapter 19 asks you to implement one.

Per-user **daily** AI quotas and the global AI budget are *not* rate limits in this sense. The LLM router enforces them from `ai_usage_logs` in PostgreSQL (chapter 10).

### 6. Pub/sub for live notifications

When a notification is created (often by a background **worker**), `notification.Service.Notify` publishes it:

```go
_ = s.broker.Publish(ctx, channel(userID), msg)   // channel = "notif:<user id>"
```

The SSE handler `GET /me/notifications/stream` subscribes to the same channel and writes each message to the open HTTP response. With Redis, the publish (in the worker process) reaches the subscriber (in any API process). The package comment explains: "With Redis, a message published by a worker process reaches a browser connected to any API instance."

Two details:

- Redis pub/sub is **fire-and-forget**. If nobody is listening, the message is gone. That is fine, because the notification is also stored in the `notifications` table, and the page loads the list when it opens.
- The subscriber uses a buffered channel (16 messages) and **drops** messages for a slow consumer instead of blocking Redis delivery: `default: // slow consumer: drop rather than block Redis delivery`.

## Why this design over alternatives

- **Optional Redis** makes local development and CI simpler (one less service), and the interfaces make the swap free. The cost is that the memory fallbacks are single-instance only.
- **PostgreSQL, not Redis, for the job queue** (ADR-009): jobs must be durable and enqueued in the same transaction as the business change. Redis lists cannot join a PostgreSQL transaction.
- **Cache-aside over write-through:** simpler, and a cache failure degrades to "slower", never to "wrong".
- **Short TTL plus delete-on-write** instead of complex invalidation graphs: easy to reason about, at the cost of occasional slightly stale dashboards.

## Common mistakes

- **Treating the cache as the source of truth.** Anything in Redis here can be lost without data loss.
- **Caching without a TTL.** Stale data lives forever and memory fills up.
- **Caching per-user data under a shared key.** Always include the user, provider or role in the key when the data differs per user.
- **Non-atomic `INCR` then `EXPIRE`** from Go: a crash in between leaves a counter that never expires.
- **Using `KEYS prefix*` in production.** It blocks Redis. ServiceSphere's `DeletePrefix` uses `SCAN` in batches of 200.
- **Forgetting the thundering herd.** When a hot key expires, many requests miss at once and all hit the database. (`GetJSON` does not coalesce concurrent misses. Look up `singleflight` if you need it.)

## Try it yourself

1. Start the API without `REDIS_URL` and find the warning in the log. Then start a local Redis, set `REDIS_URL=redis://localhost:6379/0`, restart, and run `redis-cli MONITOR` while you click around.
2. Hammer an endpoint: `for i in $(seq 1 35); do curl -s -o /dev/null -w "%{http_code}\n" -X POST localhost:8080/api/v1/auth/login -H 'Content-Type: application/json' -d '{"email":"x@y.z","password":"wrong-password-1"}'; done` and watch for 429s and the `Retry-After` header.
3. With Redis running, `redis-cli KEYS 'sess:*'` (fine on a dev box) after logging in, then log out and check that the key disappears.
4. Open two terminals with `curl -N` on the notification stream (you need the session cookies) and trigger a booking status change for that user.

## Self-check questions

1. What does "fail open" mean for the rate limiter, and why was it chosen here?
2. Why does `SessionActive` cache the negative answer ("0") too?
3. Explain the 2× burst problem of fixed windows with a concrete example.
4. Why is it acceptable that Redis pub/sub loses messages when nobody is subscribed?
5. What changes when you run two API instances *without* Redis?
