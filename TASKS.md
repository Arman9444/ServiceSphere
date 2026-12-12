# Tasks

Status words are the ones defined in [PROJECT_STATUS.md](PROJECT_STATUS.md):
Not started · In progress · Implemented · Tested · Verified · Deferred.
Evidence for each status (test names, runs) is in PROJECT_STATUS.md.

## 1. Foundation

| Task | Status |
|---|---|
| Product requirements, architecture, decisions (ADRs) | Implemented (reviewed against the code) |
| Go module layout, config, logging, error envelope, request IDs | Tested |
| Embedded SQL migrations with advisory lock (0001–0007) | Tested |
| Demo seed with clearly labelled demo accounts; refuses production | Tested |

## 2. Backend modules

| Task | Status |
|---|---|
| Auth: register, login (Argon2id), lockout, JWT + rotating refresh with reuse detection, sessions, CSRF | Verified |
| Email verification, password reset | Implemented |
| RBAC and resource-level authorization on the server | Tested |
| Users: profile, account deletion (anonymise + scrub AI/activity data) | Tested |
| Catalog: categories (incl. inactive for admins), services, images, moderation, favourites | Verified |
| Providers: profiles, verification documents, weekly availability, exceptions | Verified |
| Availability engine (time zones, notice, overlap) | Tested |
| Booking state machine; double-booking prevention (exclusion constraint + row lock) | Tested |
| Payments: sandbox PSP, signed webhooks, idempotency keys, refunds, reconciliation | Verified |
| Stripe adapter | Implemented (needs credentials) |
| Reviews, responses, reports, moderation | Verified |
| Notifications: in-app, SSE stream, email jobs | Verified |
| Support tickets with AI triage; disputes decided by humans | Tested |
| Analytics dashboards, forecasting with backtests, cancellation risk model | Tested |
| Fraud and anomaly rules with human review (no auto-bans) | Tested |
| Admin operations: AI usage and settings, evaluation runs, jobs, audit log, system, announcements | Verified |
| Transactional outbox, Postgres job queue, scheduler, retention job | Tested |
| Redis cache, rate limiting, pub/sub (+ in-memory fallbacks) | Tested |
| Upload validation and image metadata stripping | Tested |

## 3. AI features (deterministic baselines; LLM paths need a key)

| # | Task | Status |
|---|---|---|
| 1 | Conversational assistant (English/Bangla, safe tool calling) | Verified (baseline) |
| 2 | Semantic hybrid search | Tested |
| 3 | Recommendations with honest reasons | Verified |
| 4 | Review analyzer and insights | Tested |
| 5 | Intelligent booking on the deterministic engine, human confirmation | Verified |
| 6 | Knowledge assistant (RAG) with citations and role scoping | Tested |
| 7 | Controlled agent/tool calling with audit | Tested |
| 8 | Predictive analytics vs baselines | Tested |
| 9 | Provider BI assistant with number grounding | Tested |
| 10 | Support assistant (humans decide refunds and disputes) | Tested |
| 11 | Description generator that never invents qualifications | Tested |
| 12 | Fraud detection with explainable rules | Tested |
| — | Provider-independent LLM layer (Gemini, OpenAI), router with quotas, budget, fallback | Tested against fake HTTP servers; live providers need credentials |
| — | AI evaluation harness (`cmd/aieval`, admin "Run evaluation") | Tested |

## 4. Frontend

| Task | Status |
|---|---|
| Public, auth, customer, provider and admin pages wired to the real API | Verified (Playwright) |
| Accessibility (axe), 360 px layout, reduced motion | Verified (Chromium) |
| Security headers and CSP | Verified (Chromium) |
| Firefox / WebKit runs | Not started |

## 5. API documentation

| Task | Status |
|---|---|
| Human-readable contract (`docs/api/API_CONTRACT.md`) | Implemented |
| OpenAPI 3.1 + Postman collection generated from the router | Tested |

## 6. DevOps

| Task | Status |
|---|---|
| Dockerfiles (API distroless, web standalone), dev and prod compose, Caddy, backups/restore | Implemented (images build in CI; stacks and scripts not run) |
| CI: Go (Postgres + Redis), frontend, Playwright E2E, Docker builds, govulncheck, npm audit | Verified (all jobs pass on GitHub Actions) |
| Release/deploy workflow (GHCR, optional SSH deploy) | Implemented (needs a host and secrets) |
| Dependabot | Implemented |
| Metrics, tracing, alerting | Not started |

## 7. Documentation

| Task | Status |
|---|---|
| Database reference (`docs/database/DATABASE.md`) | Implemented |
| AI features reference (`docs/ai/AI_FEATURES.md`) | Implemented |
| Threat model (`docs/security/THREAT_MODEL.md`) | Implemented |
| Learning guide, chapters 00–20 (`docs/learning-guide/`) | Implemented |
| README, PROJECT_STATUS, TASKS, DEVELOPMENT_LOG | Implemented |

## 8. Open items

| Task | Status |
|---|---|
| Exercise LLM paths with a real Gemini/OpenAI key and re-run `cmd/aieval` | Not started (needs credentials) |
| Exercise Stripe test mode end to end | Not started (needs credentials) |
| Exact AI cost metering (embeddings, nil-user calls) | Deferred |
| Malware scanning / object storage for uploads | Deferred |
| Automated tests for email verification and password reset | Not started |
