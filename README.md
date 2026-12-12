# ServiceSphere

**Find Services. Book Smarter. Experience Intelligence.**

ServiceSphere is a service-booking and business-management platform with three roles — customers, service providers and administrators — and AI features built around a deterministic core: the booking engine, money handling and access control never depend on a language model.

- **Backend:** Go modular monolith (chi, pgx, PostgreSQL + optional pgvector, Redis optional, Argon2id, JWT + rotating refresh tokens, transactional outbox, Postgres job queue).
- **Frontend:** Next.js 16 / React 19 / TypeScript / Tailwind, Motion, Lucide, Recharts, React Hook Form + Zod.
- **AI:** provider-independent layer for Gemini or OpenAI with quotas, budgets, retries, fallback and usage logging. **Every AI feature also has a deterministic baseline**, so the product works without a model key, and every AI response says which engine produced it (`"engine": "llm" | "baseline"`).

> Status: a complete, tested portfolio/learning project — not a production-hardened service. See [What has been verified](#what-has-been-verified) and [PROJECT_STATUS.md](PROJECT_STATUS.md).

---

## Features

| Area | What it does |
|---|---|
| Discovery | Hybrid search (Postgres full-text + vector similarity fused with RRF) that understands English and Bangla queries such as "AC not cooling in Mirpur under 2000 taka"; filters, suggestions, provider comparison |
| Booking | Deterministic availability engine (weekly hours, day exceptions, minimum notice, booking horizon, slot interval, existing bookings; DST-safe); a state machine (`pending → accepted → confirmed → in_progress → completed`, plus cancel/reject/expire/dispute); **double booking prevented by a PostgreSQL exclusion constraint** and row locks; idempotent create |
| Payments | Sandbox PSP built in (hosted checkout + HMAC-signed webhooks) and a Stripe adapter; webhook dedupe, reconciliation job, policy-based refunds, 10 % platform fee; no card data stored |
| AI assistant | Conversational assistant (English + Bangla) with 11 tools: search, details, providers, compare, availability, booking details, my bookings, recommendations, knowledge search, and booking/cancellation **proposals that run only after the customer presses Confirm** |
| Recommendations | Content-based, collaborative ("customers who booked X also booked"), popularity and a hybrid, each with a stated reason |
| Reviews | Sentiment and aspect analysis, provider strengths/weaknesses, moderation |
| Help centre (RAG) | Answers from policy documents with citations, role-based document visibility, "I couldn't find this" instead of guessing |
| Provider BI | Dashboards, forecasts kept separate from actuals with a backtest, cancellation-risk scoring, insights and Q&A grounded in computed numbers |
| Support | Ticket triage (category, urgency, department, duplicates), staff reply drafts, dispute briefs — refunds and dispute outcomes are decided by humans |
| Description generator | Drafts service descriptions from the provider's facts only; claims of certifications, guarantees or awards are flagged and never invented |
| Fraud & anomalies | Explainable rules with evidence and scores, human review with mandatory notes, no automatic bans |
| Admin | Users, verifications, catalogue moderation, bookings, payments/refunds, reviews, disputes, tickets, fraud review, AI console (usage, budgets, feature switches, evaluation), knowledge base, jobs, audit log, announcements |

---

## Quick start

### Option A — Docker (full stack)

Requires Docker with Compose v2.

```bash
cp .env.example .env              # defaults work locally
docker compose up --build -d      # postgres(pgvector), redis, mailpit, migrate, api, worker, web
docker compose --profile demo up seed   # optional: labelled demo data
```

Web: http://localhost:3000 · API: http://localhost:8080 (docs at `/api/docs`) · captured emails: http://localhost:8025

### Option B — run the processes yourself

Requires Go 1.27+, Node 24+, PostgreSQL 16+ (extensions `citext`, `pg_trgm`, `btree_gist`; `vector` optional). Redis is optional.

```bash
export DATABASE_URL="postgres://USER:PASSWORD@localhost:5432/servicesphere?sslmode=disable"
go run ./cmd/migrate createdb     # create the database if missing
go run ./cmd/seed                 # migrations + labelled demo data
go run ./cmd/api                  # API on :8080 (also runs background workers)

cd frontend
cp .env.example .env.local        # API_ORIGIN=http://localhost:8080
npm ci && npm run dev             # web on :3000
```

### Demo accounts (created by `cmd/seed`, all `@demo.servicesphere.local`)

| Role | Email | Password |
|---|---|---|
| Admin | `admin@demo.servicesphere.local` | `ServiceSphere#2026` |
| Customer | `ayesha@demo.servicesphere.local` (+7 more) | `ServiceSphere#2026` |
| Provider | `coolbreeze@demo.servicesphere.local`, `techmedic@demo.servicesphere.local`, … | `ServiceSphere#2026` |

Demo data is synthetic and clearly labelled; never run the seed against a production database.

### Turning on a real model (optional)

Set `GEMINI_API_KEY` or `OPENAI_API_KEY` in the **backend** environment (never in the frontend). `AI_PROVIDER=auto` picks the configured one; `AI_GLOBAL_DAILY_BUDGET_USD`, per-user daily request/token quotas and per-feature switches (admin → AI console) limit spend. Without a key, everything runs on the baselines.

---

## Tests and quality gates

```bash
# Go: unit + integration + API + concurrency tests. Integration tests need a
# PostgreSQL server where they may create/drop databases; they skip without it.
export TEST_DATABASE_URL="postgres://postgres:PASSWORD@localhost:5432/postgres?sslmode=disable"
go test ./...

# Redis adapter tests use TEST_REDIS_URL when set, otherwise an in-process miniredis.

go run ./cmd/aieval -v            # AI evaluation suites (exit 1 below threshold); -offline needs no DB

cd frontend && npm run typecheck && npm run lint && npm test && npm run build

# Browser E2E + accessibility: needs the API on :8080 with the seeded demo database
# and a build made with API_ORIGIN=http://localhost:8080 (see frontend/README.md)
cd frontend && npx playwright install chromium && npm run test:e2e
```

Highlights of what the tests cover:

- **Concurrency:** 20 customers book the same slot at once → exactly one succeeds, 19 get `409 slot_unavailable` (`internal/booking`).
- **API security (full app over HTTP, `internal/server/server_test.go`):** server-side role checks on admin/provider/customer routes, CSRF on cookie-authenticated writes, cross-user access returns 404, expired vs forged vs revoked tokens, refresh-token reuse revoking the session, login lockout, idempotent booking replay, webhook signature/replay rejection, AI rate limits, data retention and account-deletion scrubbing.
- **Uploads:** EXIF/XMP/GPS metadata is stripped from JPEG, PNG and WebP images; malformed images are rejected (`internal/platform/storage`).
- **Browser (Playwright, `frontend/e2e`):** public, customer, provider and admin journeys against the real API at desktop width and 360 px; axe accessibility scans; no horizontal overflow; reduced motion; security headers and zero CSP violations.
- **Money path end to end:** book → provider accepts → sandbox checkout → signed webhook via the job queue → job completed → dispute → admin's 50 % refund paid by the refund job.
- **AI safety:** the assistant prepares but never books without confirmation, a confirmation works exactly once, the slot is re-validated at confirm time, every tool call is audited; RAG answers are cited and role-scoped; descriptions don't invent qualifications; fraud rules explain themselves and never change an account.
- **OpenAPI drift:** the spec is generated from the live router and Go types; the test fails if a route is undocumented or the file is stale.

CI (`.github/workflows/ci.yml`) runs gofmt, `go vet`, the race-enabled test suite on pgvector Postgres and Redis, the AI evaluation on a freshly seeded database, govulncheck, the frontend checks, the Playwright suite against a seeded API, and both Docker builds.

---

## What has been verified

Honest status at the time of writing (details in [PROJECT_STATUS.md](PROJECT_STATUS.md)):

| | Status |
|---|---|
| Go build, vet, full test suite against PostgreSQL 17 | **Run and passing** locally (Windows, with `-race`); Redis adapters against miniredis |
| AI evaluation suites (baseline engine) | **Run and passing**, also on a freshly seeded database |
| Frontend typecheck, lint, unit tests, production build | **Run and passing** |
| Browser E2E + accessibility (Playwright, Chromium desktop and 360 px) | **Run and passing**: 85 tests, three consecutive full runs against the real API (Firefox/WebKit not run) |
| Manual API smoke of every module against the seeded database | **Done** (customer, provider, admin flows, assistant SSE) |
| OpenAPI document | **Generated and validated** with openapi-spec-validator |
| GitHub Actions CI (Ubuntu) | **Passing**: Go suite with `-race` on pgvector Postgres + Redis (52.0 % statement coverage), AI evaluation, govulncheck clean, frontend checks, Playwright 85/85, Docker builds |
| Docker images | **Built in CI**; `docker compose config` validates both compose files |
| Compose stacks, Makefile, backup scripts, deploy workflow | **Written, not run** — Docker and make were not available on the development machine; the deploy workflow runs only on release tags |
| LLM paths (Gemini/OpenAI) | **Implemented, not exercised** against a real provider — no API key was available |
| Stripe adapter | **Implemented, not exercised** — needs Stripe test keys |
| SMTP delivery | Uses a log mailer locally; Mailpit in Docker; real SMTP needs credentials |

The AI evaluation cases were written by the developers of this project and are a **regression guard**, not an independent benchmark: 100 % on them means "no known case regressed", not "the AI is perfect".

---

## Project layout

```
cmd/            api, worker, migrate, seed, aieval, healthcheck
internal/
  app/          composition root (manual dependency injection)
  server/       router, middleware wiring, API tests, OpenAPI generator
  auth/ user/ provider/ catalog/ booking/ payment/ review/ notification/
  search/ recommendation/ analytics/ support/ fraud/ ops/ events/ jobs/ audit/
  ai/           llm (router, providers), agent, assistant, rag, nlp, embedding,
                reviewai, supportai, bizai, descgen, eval
  platform/     config, database, httpx, middleware, cache, ratelimit, pubsub,
                idempotency, mailer, storage, logger, validate, apperr
migrations/     embedded SQL migrations
knowledge/docs/ built-in help-centre documents (RAG)
api/            openapi.yaml (generated), postman_collection.json (generated)
frontend/       Next.js app
deploy/         production compose + Caddy
scripts/        backup / restore
docs/           architecture, API contract, database, AI features, security, learning guide
```

## Documentation

- Architecture: [docs/architecture/ARCHITECTURE.md](docs/architecture/ARCHITECTURE.md), decisions: [docs/architecture/DECISIONS.md](docs/architecture/DECISIONS.md), product requirements: [docs/architecture/PRD.md](docs/architecture/PRD.md)
- API: [docs/api/API_CONTRACT.md](docs/api/API_CONTRACT.md), [api/openapi.yaml](api/openapi.yaml) (served at `/api/docs`), [api/postman_collection.json](api/postman_collection.json)
- Database: [docs/database/DATABASE.md](docs/database/DATABASE.md) — ER diagrams, constraints, indexes, double-booking prevention, retention
- AI: [docs/ai/AI_FEATURES.md](docs/ai/AI_FEATURES.md)
- Security: [docs/security/THREAT_MODEL.md](docs/security/THREAT_MODEL.md)
- Learning guide for students: [docs/learning-guide/](docs/learning-guide/README.md)
- Progress: [PROJECT_STATUS.md](PROJECT_STATUS.md), [TASKS.md](TASKS.md), [DEVELOPMENT_LOG.md](DEVELOPMENT_LOG.md)

## Deployment

`deploy/docker-compose.prod.yml` runs the stack behind Caddy (automatic HTTPS) on a single host with internal-only Postgres/Redis and daily backups (`scripts/backup.sh`; restore with `scripts/restore.sh` into a new database). Pushing a `v*` tag runs `.github/workflows/deploy.yml`, which publishes images to GHCR and — only if deploy secrets are configured — deploys over SSH. Production refuses to start without `JWT_SECRET`, `COOKIE_SECURE=true` and a webhook secret.

## Security notes

Secrets live only in the backend environment (`.env` is git-ignored; `.env.example` has no values). Passwords use Argon2id; refresh tokens rotate and reuse of an old token revokes the session; cookie-authenticated writes require a CSRF header; role and ownership checks are enforced on the server for every route; uploads are size-limited and type-checked by content (magic bytes); webhooks are signature-verified and deduplicated; AI tools act only within the caller's own data and state-changing actions need human confirmation. See the threat model for residual risks.
