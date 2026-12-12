# 16 — Deployment and Monitoring

> **Honesty note: read this first.**
> ServiceSphere has **never been deployed**. The production compose file, the Caddyfile, the backup scripts and the release workflow exist, and this chapter describes them accurately. However:
>
> - none of them has been executed. Docker is not installed on the development machine. CI builds the images but never starts the production stack, and the release workflow runs only on `v*` tags, which have never been pushed;
> - there is no server, domain or DNS record;
> - the Stripe adapter and the LLM paths have never run against the real services.
>
> The root README calls the project "a complete, tested portfolio/learning project — not a production-hardened service". Read this chapter as "how it is designed to be deployed", not "how it runs today".

## What problem it solves

Code on your laptop helps nobody. **Deployment** is the work of getting it onto a server that strangers can reach, safely:

- HTTPS
- secrets kept out of the code
- the database not exposed to the internet
- a repeatable way to ship the next version

**Monitoring** answers the question that follows: *is it still working, and how would we know if it was not?* A backend with background workers can look fine from the outside while the job queue silently fills up. So you need signals that show the inside.

## How ServiceSphere does it

### 1. The production picture

Everything runs on **one host** with Docker Compose (`deploy/docker-compose.prod.yml`). Caddy is the only container that publishes ports.

```mermaid
flowchart LR
    U((Browser)) -- "HTTPS :443 / HTTP :80" --> C[caddy<br/>TLS + routing]
    subgraph internal["Docker network: internal (no published ports)"]
        C -- "/api/* /uploads/* /healthz /readyz" --> A[api :8080]
        C -- "everything else" --> W[web :3000<br/>Next.js]
        W -- "server-side calls<br/>API_ORIGIN=http://api:8080" --> A
        A --> P[(postgres<br/>pgvector pg17)]
        A --> R[(redis<br/>256 MB, LRU, no persistence)]
        K[worker] --> P
        K --> R
        M[migrate<br/>one-shot] --> P
        B[backup<br/>daily pg_dump] --> P
    end
```

The services, compared with the dev stack from chapter 15:

| Service | Production differences |
|---|---|
| `caddy` | New. `caddy:2-alpine`, ports 80, 443 and 443/udp (HTTP/3). Certificates are stored in the `caddy_data` volume. |
| `postgres` | **No published port.** `shm_size: 256mb`, `stop_grace_period: 60s` |
| `redis` | No published port; `--maxmemory 256mb --maxmemory-policy allkeys-lru`; still no persistence |
| `migrate`, `api`, `worker` | Use a **prebuilt** image `${IMAGE_PREFIX}-api:${IMAGE_TAG}` instead of building on the server |
| `web` | Prebuilt `${IMAGE_PREFIX}-web:${IMAGE_TAG}` |
| `backup` | New: a daily logical backup (section 6) |
| `mailpit`, `seed` | **Absent.** Real SMTP is configured through variables, and demo data never goes near production. |

Every service also gets **log rotation**, through one YAML anchor:

```yaml
# Rotate every container's logs (Docker's default json-file never rotates).
x-logging: &logging
  driver: json-file
  options: { max-size: "20m", max-file: "5" }
```

Each service then says `logging: *logging`: the backend anchor (so `migrate`, `api` and `worker`), plus caddy, postgres, redis, web and backup. That caps logs at about 100 MB per container. Without it, a busy container's log file grows until the disk is full, unless the Docker daemon has been configured to rotate logs.

### 2. Configuration and the production safety net

The prod compose file pins the values that must never be wrong in production:

```yaml
environment: &backend-env
  APP_ENV: production
  LOG_FORMAT: json
  DATABASE_URL: postgres://servicesphere:${POSTGRES_PASSWORD:?set POSTGRES_PASSWORD}@postgres:5432/servicesphere?sslmode=disable
  REDIS_URL: redis://redis:6379/0
  PUBLIC_URL: https://${DOMAIN:?set DOMAIN}
  TRUST_PROXY: "true"
  COOKIE_SECURE: "true"
  JWT_SECRET: ${JWT_SECRET:?set JWT_SECRET}
  PAYMENT_GATEWAY: ${PAYMENT_GATEWAY:?set PAYMENT_GATEWAY (stripe, or sandbox for a demo)}
  ALLOW_SANDBOX_PAYMENTS: ${ALLOW_SANDBOX_PAYMENTS:-false}
  # ... SMTP, Stripe, Gemini/OpenAI keys, AI_GLOBAL_DAILY_BUDGET_USD (default 5)
```

The `${VAR:?message}` syntax makes Compose **refuse to start** when the variable is missing. A typo in `.env` becomes a clear error instead of an empty secret.

The Go side has a second safety net. `config.Load()` ends with `return c, c.Validate()`, and every program calls it at startup. In `internal/platform/config/config.go`:

```go
func (c *Config) Validate() error {
	var errs []error
	if c.Env == "production" {
		if len(c.JWTSecret) < 32 {
			errs = append(errs, errors.New("JWT_SECRET must be at least 32 characters in production"))
		}
		if !c.CookieSecure {
			errs = append(errs, errors.New("COOKIE_SECURE must be true in production"))
		}
		if c.PaymentGateway == "sandbox" && !c.AllowSandboxPayments {
			errs = append(errs, errors.New("PAYMENT_GATEWAY=sandbox in production lets customers mark their own payments as paid; "+
				"use PAYMENT_GATEWAY=stripe, or set ALLOW_SANDBOX_PAYMENTS=true for a demo deployment where no real money is involved"))
		}
		if c.PaymentGateway == "sandbox" && c.SandboxWebhookSecret == "" {
			errs = append(errs, errors.New("SANDBOX_WEBHOOK_SECRET is required"))
		}
	}
	if c.PaymentGateway == "stripe" && (c.StripeSecretKey == "" || c.StripeWebhookSecret == "") {
		errs = append(errs, errors.New("PAYMENT_GATEWAY=stripe requires STRIPE_SECRET_KEY and STRIPE_WEBHOOK_SECRET"))
	}
	// ... fee and pool-size range checks
	return errors.Join(errs...)
}
```

Notice three things:

- **`errors.Join`** reports *all* problems at once, not only the first. You fix them in one go.
- **"Fail closed" for money.** The sandbox gateway lets a customer press "pay" with no money moving. That is fine for a demo, but dangerous for real customers. Production refuses it unless someone *explicitly* sets `ALLOW_SANDBOX_PAYMENTS=true`.
- **`cmd/seed` has its own guard:** it refuses to run when `APP_ENV=production`, because the demo accounts use a public password.

Where secrets live:

- **Application secrets** (`JWT_SECRET`, `POSTGRES_PASSWORD`, Stripe/SMTP/AI keys) are in a `.env` file **on the server**, never in git and never in GitHub.
- **GitHub secrets** hold only what the deploy job needs to reach the server over SSH.

### 3. Caddy: HTTPS and routing (`deploy/Caddyfile`)

```caddy
{
	email {$ACME_EMAIL}
}

{$DOMAIN} {
	header {
		Strict-Transport-Security "max-age=31536000; includeSubDomains"
		-Server
	}

	@backend path /api/* /uploads/* /healthz /readyz
	handle @backend {
		reverse_proxy api:8080 {
			flush_interval -1
			header_up X-Real-IP {remote_host}
		}
	}

	# Only the web app is compressed: API responses include server-sent event
	# streams (assistant replies, notifications) that must not be buffered.
	handle {
		encode zstd gzip
		reverse_proxy web:3000
	}

	log {
		output stdout
		format json
	}
}
```

Line by line:

- **Automatic HTTPS.** Writing a bare domain as the site address makes Caddy get a Let's Encrypt certificate and renew it on its own. `ACME_EMAIL` is the contact address for the certificate authority. Certificates are kept in the `caddy_data` volume, so restarts do not request new ones.
- **HSTS** tells browsers "only ever use HTTPS for this site, for a year". Note `includeSubDomains`: it also affects every subdomain of `DOMAIN`.
- **`-Server`** removes the `Server` header, so the response does not advertise the software.
- **API traffic goes straight to Go.** `/api/*` and `/uploads/*` skip Next.js entirely. So the Next.js streaming route handlers from chapter 17 (step 1) are used only in development; in production, Caddy talks to the Go SSE endpoints directly.
- **`flush_interval -1`** means "flush every write immediately". Without it, a proxy may buffer an SSE stream, and assistant replies arrive in one lump at the end.
- **No compression for the API, for the same reason.** `encode zstd gzip` is applied only to the web app.
- **`header_up X-Real-IP {remote_host}`** sets the real client IP, *overwriting* anything the client sent. The API runs with `TRUST_PROXY=true`, so `ClientMeta` in `internal/platform/middleware/middleware.go` reads that header first:

  ```go
  // X-Forwarded-For is only trusted when trustProxy is true (i.e. we run behind
  // Caddy/Next.js); otherwise any client could spoof its IP and bypass rate limits.
  ```

  Rate limits and login lockouts (chapters 06 and 08) depend on that IP being honest.

One observation: `/healthz` and `/readyz` are routed publicly. Anyone can see whether your database and Redis are up. That is harmless for a demo; a stricter setup would keep readiness internal.

### 4. The release pipeline (`.github/workflows/deploy.yml`)

```mermaid
sequenceDiagram
    autonumber
    participant Dev as Developer
    participant GH as GitHub Actions
    participant Reg as ghcr.io
    participant S as Server (Docker)
    Dev->>GH: git push tag v1.2.0 (or manual run)
    GH->>GH: images job: build API + web images<br/>(VERSION = tag)
    GH->>Reg: push -api:v1.2.0, -api:latest, -web:v1.2.0, -web:latest
    alt DEPLOY_HOST and DEPLOY_SSH_KEY secrets set
        GH->>S: SSH: cd DEPLOY_PATH
        S->>Reg: docker compose pull
        S->>S: docker compose up -d --remove-orphans<br/>(migrate → api/worker → web → caddy)
        loop up to 30 × 5 s
            S->>S: exec api /app/healthcheck http://127.0.0.1:8080/readyz
        end
        S->>S: docker image prune -f
    else secrets missing
        GH->>GH: "images were published, deploy skipped"
    end
```

The important parts:

- **Triggers:** a pushed tag matching `v*`, or a manual run (`workflow_dispatch`). A tag build uses the tag as the image tag. A manual run uses `sha-<first 12 characters of the commit>`.
- **Registry login** uses the built-in `GITHUB_TOKEN`, with `permissions: packages: write`. No extra credentials are needed to publish.
- **The deploy job is optional.** It checks `HAS_TARGET: ${{ secrets.DEPLOY_HOST != '' && secrets.DEPLOY_SSH_KEY != '' }}`. Without those secrets, the images are still published and the deploy is skipped with a message, so the workflow does not fail just because no server is configured yet.
- **`environment: production`** lets you add GitHub protection rules, such as a required reviewer before the deploy runs.
- **`concurrency: group: deploy, cancel-in-progress: false`**: two deploys never run at the same time, and a running deploy is never killed halfway.
- **Smoke check.** After `up -d`, the job runs the health check binary *inside* the API container for about 150 seconds (30 tries, 5 s apart). If the API never becomes ready, it prints the last 100 log lines and exits with code 1, so the workflow run turns red.

What the server needs beforehand (from the comments in `deploy.yml` and the prod compose file):

- Docker Engine with Compose v2.
- A DNS A/AAAA record for `DOMAIN` pointing at the server, with ports 80 and 443 open.
- A **checkout of the repository**. `DEPLOY_PATH` is its `deploy/` folder, which must hold `docker-compose.prod.yml`, `Caddyfile` and `.env`. The backup service mounts `../scripts/backup.sh`, which is why the whole checkout is needed.
- If the published images are private, the server must also be logged in to `ghcr.io`. The workflow does not do that for you.

What the pipeline does **not** do:

- **It does not update the files on the server.** Only the *images* change. If a release changes `docker-compose.prod.yml` or the `Caddyfile`, someone has to update the server's checkout by hand.
- **No zero-downtime deploy.** `up -d` recreates each changed container, and there is one API container, so there is a short gap while it restarts. Blue-green or rolling deploys are **not present**.
- **No automated rollback.** To go back, run `IMAGE_TAG=<older tag> docker compose -f docker-compose.prod.yml --env-file .env up -d` on the server. A variable set in the shell wins over the `.env` file. Two warnings:
  - migrations are **forward-only** (only `*.up.sql` files exist), so the older code must cope with the newer schema;
  - `docker image prune -f` has removed old images, so the older tag will be pulled again.

### 5. Shutting down cleanly during a deploy

When Docker recreates a container, it sends `SIGTERM`. `cmd/api/main.go` handles it:

1. stop accepting connections;
2. let in-flight requests finish;
3. stop the workers and let in-flight jobs finish;
4. close the pool.

The whole sequence is limited by `SHUTDOWN_TIMEOUT` (default **20 s**).

Docker, however, waits only **10 seconds** by default before sending `SIGKILL`. With the default, a slow shutdown would be cut short. So both compose files raise the grace period for the backend services:

```yaml
# Longer than SHUTDOWN_TIMEOUT (20 s) so in-flight requests and jobs finish
# before Docker sends SIGKILL (its default grace period is 10 s).
stop_grace_period: 30s
```

PostgreSQL gets `stop_grace_period: 60s` in production, so it has time to finish a clean shutdown and does not need crash recovery on the next start.

The rule to remember: **the platform's grace period must be longer than the application's own shutdown timeout**. Otherwise the timeout in your code never gets a chance to apply.

Even if a process is killed, nothing is lost permanently:
- jobs that were killed mid-run are picked up again by the reaper (chapter 09);
- job handlers are written to be idempotent.

### 6. Backups and restore (`scripts/backup.sh`, `scripts/restore.sh`)

The `backup` service uses the same `pgvector/pgvector:pg17` image, because it already contains `pg_dump`. It loops forever:

```yaml
entrypoint: ["/bin/sh", "-c", "while true; do /scripts/backup.sh || echo 'backup failed'; sleep 86400; done"]
```

The script:

```sh
pg_dump --format=custom --no-owner --no-privileges --file="$FILE.partial" "$DB"
# Verify the archive is readable before publishing it.
pg_restore --list "$FILE.partial" > /dev/null
mv "$FILE.partial" "$FILE"
...
find "$BACKUP_DIR" -name "${DB}_*.dump" -type f -mtime +"$KEEP_DAYS" -print -delete
```

Good habits to copy from it:

- **Write to `.partial`, verify, then rename.** A half-written dump never looks like a valid backup.
- **Custom format** (`-Fc`) is compressed, and you can restore single tables from it.
- **Retention**: dumps older than `BACKUP_KEEP_DAYS` (default 14) are deleted.
- The script's own warning: *"a backup on the same disk as the database is not a backup."* The `backups` volume lives on the same host. Copying dumps **off the host** (object storage, another machine) is **planned / left to the operator**; nothing in the repo does it.

Restoring follows the rule "never restore over the live database":

```sh
createdb "$TARGET"
pg_restore --no-owner --no-privileges --exit-on-error --dbname="$TARGET" "$FILE"
psql --dbname="$TARGET" -Atc "SELECT 'restored: ' || count(*) || ' users, ' || (SELECT count(*) FROM bookings) || ' bookings' FROM users"
```

The steps are: restore into a **new** database, check the counts, and only then point `DATABASE_URL` at it.

A backup you have never restored is a hope, not a backup. Neither script has been run yet.

### 7. Health checks

`internal/server/router.go` has two endpoints:

```go
r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { httpx.OK(w, map[string]string{"status": "ok"}) })
r.Get("/readyz", readiness(a))
```

```go
func readiness(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		checks := map[string]string{"database": "ok", "redis": "disabled"}
		status := http.StatusOK
		if err := a.Pool.Ping(ctx); err != nil {
			checks["database"], status = "unavailable", http.StatusServiceUnavailable
		}
		if a.Redis != nil {
			checks["redis"] = "ok"
			if err := a.Redis.Ping(ctx).Err(); err != nil {
				checks["redis"], status = "unavailable", http.StatusServiceUnavailable
			}
		}
		httpx.JSON(w, status, map[string]any{"data": checks})
	}
}
```

| Endpoint | Question it answers | Used by |
|---|---|---|
| `/healthz` | "Is the process alive?" Always 200 | Simple liveness probes |
| `/readyz` | "Can it serve real requests?" 503 if Postgres or Redis does not answer within 2 s | The image `HEALTHCHECK`, the deploy smoke check, `depends_on: service_healthy` |

The request logger writes health checks at **debug** level, so a probe every 15 seconds does not flood the logs.

**The worker has no health check.** It serves no HTTP, so its health check is disabled (chapter 15). A stuck worker is only visible through the signals in section 9.

### 8. Logs

Every program logs JSON in production (`LOG_FORMAT=json`). The request middleware (`internal/platform/middleware/middleware.go`, `Logger`) writes **one line per request**:

```go
log.LogAttrs(r.Context(), level, "http request",
	slog.String("method", r.Method),
	slog.String("path", r.URL.Path),
	slog.Int("status", status),
	slog.Int("bytes", ww.BytesWritten()),
	slog.Int64("duration_ms", time.Since(start).Milliseconds()),
	slog.String("ip", meta.IP),
	slog.String("request_id", meta.RequestID),
)
```

- **The level follows the status:** 5xx responses are `ERROR` and 4xx responses are `WARN`. Grepping for `"level":"ERROR"` finds real problems fast.
- **`request_id`** is also in every error response body (chapter 03). When a user reports an error, you search the logs for that one ID.
- **The job queue** logs `job_id`, `kind`, `attempt` and `duration_ms`. A job that keeps failing shows `"job failed, will retry"` (WARN), and one that gives up shows `"job moved to dead-letter"` (ERROR).
- **Redaction:** `internal/platform/logger/logger.go` replaces the value of any attribute named `password`, `token`, `refresh_token`, `access_token`, `authorization`, `api_key`, `secret` or `cookie` with `[REDACTED]`. It is a last line of defence, not permission to log secrets.
- **Caddy** writes its own JSON access log to stdout.

Reading them on the server: `docker compose -f docker-compose.prod.yml logs -f api worker`. Shipping logs to a central store (Loki, ELK, a hosted service) is **planned / not present**.

### 9. Built-in monitoring: the admin endpoints

There is no metrics server. Instead, the admin console reads monitoring data straight from PostgreSQL and the running process. All these routes are under `/api/v1/admin` and require the admin role (`internal/ops/handler.go`):

| Endpoint | What it shows |
|---|---|
| `GET /admin/system` | Version, uptime, DB pool stats, job queue counts, outbox lag, Redis status, AI provider/model/embedder/pgvector |
| `GET /admin/jobs?status=dead\|failed\|pending\|running\|done` | The job list, with `last_error` |
| `POST /admin/jobs/{id}/retry` | Re-queues a dead or failing job (written to the audit log as `job.retried`) |
| `GET /admin/ai/overview` | Today's LLM requests, tokens and cost; a 14-day series with fallback counts; tool-call counts; sentiment mix |
| `GET`/`POST /admin/ai/eval` | Last evaluation report / run the eval suites now |
| `GET /admin/audit-logs` | Who did what: logins and failed logins, refresh-token reuse, refunds, user status changes, moderation, job retries, AI setting changes |

`/admin/system` is the closest thing to a dashboard. From `internal/ops/ops.go`:

```go
out := map[string]any{
	"version":        Version,
	"uptime_seconds": int(time.Since(s.started).Seconds()),
	"database": map[string]any{"status": "ok", "total_conns": st.TotalConns(), "idle_conns": st.IdleConns(), "acquired_conns": st.AcquiredConns(),
		"max_conns": st.MaxConns(), "acquire_count": st.AcquireCount(), "empty_acquire_count": st.EmptyAcquireCount()},
	"ai": map[string]any{"provider": s.ai.Provider(), "model": s.ai.Model(), "embeddings": s.embedder, "pgvector": s.pgvector},
}
// ... queue counts from the jobs table, then:
_ = s.pool.QueryRow(ctx, `SELECT extract(epoch FROM now() - min(created_at))::float8 FROM outbox_events WHERE dispatched_at IS NULL`).Scan(&lag)
```

AI cost and fallbacks come from the `ai_usage_logs` table (migration `0006_ai.up.sql`). The router writes one row per AI call (chapter 10), with these columns:

- `feature`
- `engine` (`llm` or `baseline`)
- `provider` and `model`
- `input_tokens` and `output_tokens`
- `cost_micros` (an estimate)
- `latency_ms`
- `status` (`ok`, `error`, `fallback`, `quota_exceeded`, `cached`)

The global daily budget (`AI_GLOBAL_DAILY_BUDGET_USD`, default 5 in the prod compose) caps the spend. Once it is reached, features fall back to their baselines.

### 10. What to watch

| Signal | Where | What it probably means |
|---|---|---|
| `/readyz` returns 503 | Docker health status, `docker compose ps` | Postgres or Redis unreachable |
| `outbox_lag_seconds` keeps growing | `/admin/system` | **The worker is down or stuck.** Events are not being turned into jobs. The worker has no health check, so this is the main signal. |
| `queue.dead` > 0 | `/admin/system`, then `/admin/jobs?status=dead` | A job failed permanently: read `last_error`, fix, retry |
| `queue.failing` rising | same | Jobs are retrying with backoff, e.g. SMTP or a payment provider is down |
| `acquired_conns` = `max_conns`, `empty_acquire_count` climbing | `/admin/system` | Pool exhaustion: slow queries or a connection leak (chapter 04) |
| `"level":"ERROR"` lines | `docker compose logs api worker` | 5xx responses, panics (`"panic recovered"`), dead-lettered jobs |
| Many fallbacks, cost near budget | `/admin/ai/overview` | LLM provider errors, or budget exhausted, so baselines answer |
| Eval suite below threshold | `/admin/ai/eval` | A change made an AI baseline worse |
| `backup failed` in the backup container's log; newest dump older than a day | `docker compose logs backup`, the `backups` volume | Backups are broken |
| Disk usage of volumes | the host | Not monitored by anything in the repo |

### 11. Housekeeping: data retention

A daily job, `maintenance.retention` (`internal/app/app.go`, `EnforceRetention`), deletes data that is no longer needed. Some examples:

| Data deleted | After |
|---|---|
| Dispatched outbox events, finished jobs | 7 days |
| Idempotency keys | 2 days |
| Read notifications | 90 days |
| Stored emails | 30 days |
| Dead jobs | 30 days |
| AI tool-call records | 90 days |
| AI usage logs | 365 days |
| Webhook payloads | 90 days after processing |
| Recommendation events, search history | 180 days |

It also deletes embeddings whose service, knowledge chunk or ticket no longer exists. `audit_logs` are **deliberately kept**: "they are the append-only security and financial trail". Without this job, tables that only ever grow would slowly make backups, queries and the outbox-lag query slower.

The job handler is a one-liner that calls the exported `(*App).EnforceRetention`, so `TestRetentionAndAccountDeletion` can run the real retention code directly. The same test checks the other privacy path, account deletion. That path removes a user's personal rows in one transaction and keeps only anonymised tool-call statistics (chapter 09).

### 12. What is not there yet

Being clear about gaps is part of operating a system. None of the following exists in the repository:

| Missing piece | Status |
|---|---|
| `/metrics` endpoint (Prometheus) and dashboards | Planned; it is exercise H5 in chapter 19 |
| Distributed tracing (OpenTelemetry) | Not present |
| Alerting / paging (e.g. "outbox lag > 5 min") | Not present: someone has to look at `/admin/system` |
| External uptime monitoring | Not present |
| Central log storage | Not present |
| Off-host backup copies | Planned / operator task (the script tells you to do it) |
| Object storage and malware scanning for uploads | Planned: uploads live in a local Docker volume. Image metadata is stripped before storing (chapter 06), but there is no scanning or re-encoding. `docs/security/THREAT_MODEL.md` lists this as an accepted residual risk. |
| Zero-downtime deploys, automated rollback, down migrations | Not present |
| More than one host, managed database, Kubernetes | Not present: this is a single-host design |

## Why this design (and not something else)

| Choice | Alternative | Why this one |
|---|---|---|
| One host with Compose | Kubernetes, a PaaS | Cheapest and easiest to understand for a project of this size. The services are already split (api/worker/web), so moving later is possible. |
| Caddy | Nginx + certbot | Automatic HTTPS and renewal in a 30-line config; flush and header settings are one line each. |
| Prebuilt images from CI | `git pull && docker build` on the server | The server needs no Go or Node toolchain. The exact image that CI built is what runs. Every version has a tag you can go back to. |
| Fail-closed config validation | Warnings in the log | A misconfigured production instance should not start at all, especially around payments. |
| Admin endpoints reading Postgres | A full metrics stack | Zero extra infrastructure, and the truth (jobs, outbox) is in the database anyway. **Cost:** no history, no alerts, and someone has to look. |
| Logical `pg_dump` backups | Physical backups with point-in-time recovery | Simple and portable. **Cost:** up to 24 hours of data can be lost; PITR (WAL archiving) is the upgrade. |

## Common mistakes

- **Using the sandbox gateway with real customers.** `ALLOW_SANDBOX_PAYMENTS=true` exists for demos only.
- **`TRUST_PROXY=true` without a proxy in front.** Clients can then send a fake `X-Real-IP` and get around per-IP rate limits. Set it only when a proxy you control overwrites the header, as Caddy does here.
- **Publishing the database port** "just to check something". Use `docker compose exec postgres psql` instead.
- **Keeping backups only on the same disk**, and never testing a restore.
- **Watching only `/readyz`.** The API can be perfectly "ready" while the worker has been dead for hours. Watch the outbox lag and the queue.
- **Assuming a deploy also updates the compose file.** It only pulls new images.
- **Rolling back code past a migration.** Migrations only go forward. Write them so that the previous release still works with the new schema (add columns first, remove them a release later).
- **Compressing or buffering SSE** in a proxy. Responses then arrive all at once at the end.
- **Logging secrets "temporarily".** The redaction list catches only certain attribute names.

## Try it yourself

All of these run on your own machine, against your own API and database.

1. Call `curl -i localhost:8080/healthz` and `curl -i localhost:8080/readyz`. Compare the bodies. Then run your API with a wrong `REDIS_URL` and see what happens at startup (hint: `app.New` pings Redis and refuses to start).
2. Start your API with `APP_ENV=production JWT_SECRET=short`. Read every error message `Validate` prints. Fix them one by one until it starts.
3. Run your API with `WORKERS_ENABLED=false` and no worker. Create a booking, then watch `outbox_lag_seconds` in `GET /api/v1/admin/system` grow. Start `go run ./cmd/worker` and watch it drop back to 0.
4. If you have the PostgreSQL client tools, run `BACKUP_DIR=./backups scripts/backup.sh` against your local database (set `PGHOST`, `PGUSER`, `PGPASSWORD`, `PGDATABASE`). Restore it with `scripts/restore.sh <file> servicesphere_restore_test` and compare the counts. Drop the test database afterwards.
5. Trigger a 4xx error, copy the `request_id` from the error body, and find the matching log line.
6. Thought exercise: you add a `/metrics` endpoint (exercise H5). Change the Caddyfile so that it is **not** reachable from the internet.

## Self-check questions

1. Why does only Caddy publish ports, and how does the API still learn the real client IP?
2. Name the two layers that stop a production instance from starting with a missing `JWT_SECRET`.
3. The API is "healthy" but no confirmation emails go out. Which number in `/admin/system` do you check first, and why?
4. Why does `backup.sh` write to a `.partial` file first, and what does the script say about backups on the same disk?
5. Walk through what happens between `git push origin v1.2.0` and the deploy job printing `deployed v1.2.0`. What does the pipeline *not* update on the server?
