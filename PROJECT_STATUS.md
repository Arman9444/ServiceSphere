# Project status

Last updated: 2026-12-12.

Status words (used everywhere in this repo):

| Status | Meaning |
|---|---|
| Not started | Nothing exists yet |
| In progress | Partly built |
| Implemented | Code exists and builds; no automated test covers it yet |
| Tested | Automated tests cover it and were **run and passed** |
| Verified | Tested **and** exercised end to end against the running system (API smoke with real HTTP and the seeded database) |
| Deferred | Consciously postponed; reason given |

Environment used for verification: Windows 11, Go 1.27 (tests also run with `-race`), Node 24, Chromium (Playwright), PostgreSQL 17 (no pgvector extension, so vectors use the `real[]` fallback), no Redis server (adapters tested against miniredis), no Docker, no LLM key, no Stripe key.

GitHub Actions (Ubuntu) also runs everything below on each push. Run [48954764508](https://github.com/Arman9444/ServiceSphere/actions/runs/48954764508) (commit `ed235fe`) passed all four jobs: the Go suite with `-race` on `pgvector/pgvector:pg17` (so the pgvector column path) and a real Redis 7, 52.0 % cross-package statement coverage, the AI evaluation on a freshly seeded database, govulncheck (no vulnerabilities), the frontend checks, `npm audit` (0 vulnerabilities), Playwright 85/85, and both Docker image builds.

## Backend

| Area | Status | Evidence / notes |
|---|---|---|
| Auth: register, login, Argon2id, lockout, JWT access + rotating refresh with reuse detection, sessions, logout-all | Verified | API smoke; browser E2E sign-in; `TestAccessTokenErrors`, `TestRefreshTokenReuseRevokesTheSession`, `TestLoginLockout` |
| CSRF (double-submit) | Tested | `TestCSRFRequiredForCookieAuthenticatedWrites` |
| Email verification, password reset | Implemented | Wired to the log mailer; no automated test |
| RBAC + resource ownership on the server | Tested | `TestRoleChecksAreEnforcedByTheServer`, cross-user checks in assistant, booking, dispute, ticket, checkout tests |
| Catalogue (categories, services, images, moderation, favourites) | Verified | API smoke; `TestProviderCreatesServiceWithoutOptionalFields`, `TestAdminSeesInactiveCategories` |
| Availability engine (slots) | Tested | `internal/booking/slots_test.go` (DST, notice, overlap) |
| Booking state machine | Verified | `booking_integration_test.go`, money-path test, smoke |
| Double-booking prevention | Tested | `TestConcurrentBookingsForSameSlot` (20 concurrent requests → 1 success, 19 × 409) |
| Payments: sandbox PSP, webhooks, idempotency, refunds, reconciliation | Verified | `TestPaidBookingDisputeAndRefund`, `TestPaymentWebhookSignatures`, `TestIdempotentBookingReplay` |
| Production guards (sandbox gateway refused in production unless allowed; seed refuses production) | Tested | `TestProductionValidation` (config); seed guard by inspection |
| Uploads: type sniffing, random names, metadata (EXIF/GPS) stripping | Tested | `internal/platform/storage/strip_test.go` (JPEG/PNG/WebP, malformed files rejected) |
| Stripe adapter | Implemented — **needs credentials** | Not exercised: no Stripe test keys |
| Reviews + moderation | Verified | API smoke; review analysis via eval suite |
| Notifications (in-app, SSE stream, email) | Verified | SSE stream observed delivering booking events; email via log mailer only |
| Support tickets, disputes | Tested | `TestSupportTicketTriageAndPrivacy`, `TestPaidBookingDisputeAndRefund` |
| Analytics dashboards, forecasts, risk model | Verified | `analytics_test.go`, `TestProviderAndAdminAI`, smoke |
| Fraud/anomaly rules + review | Tested | `TestScanFlagsExplainsAndNeverPunishes` (found and fixed a float rounding bug) |
| Ops console (AI usage, settings, eval, jobs, audit, system, announcements) | Verified | smoke + `TestProviderAndAdminAI` |
| Transactional outbox, job queue, scheduler | Tested | exercised by the money-path test (webhook delivery and refund jobs run through the real queue) |
| Redis (cache, rate limit, pub/sub) | Tested | Same contract tests for the Redis and in-memory adapters (`cache_test.go`, `ratelimit_test.go`, `pubsub_test.go`); locally against miniredis (Redis protocol, Lua, pub/sub), in CI against a real Redis 7 service (passing). Fixed a lost-first-message race in Redis subscribe |
| Retention job + account-deletion scrubbing | Tested | `TestRetentionAndAccountDeletion` |
| Rate limiting | Tested | `TestAIRateLimit` |
| OpenAPI 3.1 + Postman | Tested | Generated from the router (`TestOpenAPI`), validated with openapi-spec-validator |

## AI features

All run on deterministic baselines here. LLM paths are **Implemented — needs credentials** (Gemini/OpenAI key) until exercised.

| # | Feature | Baseline status | Notes |
|---|---|---|---|
| 1 | Conversational assistant (EN/BN, 11 tools, confirmations) | Verified | SSE smoke; `TestAssistantBookingNeedsConfirmation`, `TestAssistantConfirmRevalidatesTheSlot`; intents eval |
| 2 | Semantic hybrid search | Tested | search relevance eval (hit@3 on seeded data); admin switch `TestSearchAndRecommendationSwitches`; the pgvector path runs in CI (pgvector image); locally the `real[]` fallback |
| 3 | Recommendations with reasons | Verified | smoke; admin switch `TestSearchAndRecommendationSwitches` |
| 4 | Review analyzer | Tested | sentiment eval suite, `reviewai_test.go` |
| 5 | Intelligent booking on the deterministic engine | Verified | slots come only from the availability engine |
| 6 | RAG help assistant | Tested | `rag_test.go`, knowledge eval, `TestKnowledgeAnswersAreCitedAndScopedByRole` |
| 7 | Controlled agent/tool calling | Tested | `agent_test.go` (validation, limits, audit); baseline tool use audited too |
| 8 | Predictive analytics | Tested | forecast/backtest + risk model tests; model used only when it beats the baseline (`TestModelUsedOnlyWhenItBeatsTheBaseline`) |
| 9 | Provider BI assistant | Tested | `TestProviderAndAdminAI`; number grounding incl. Bangla digits (`TestCheckGrounded`) |
| 10 | Support assistant | Tested | triage eval, support tests |
| 11 | Description generator | Tested | `TestProviderAndAdminAI` (warning + no invented claims); `TestScrubKeepsOnlyProvidedNumbersAndClaims` |
| 12 | Fraud & anomaly detection | Tested | `TestScanFlagsExplainsAndNeverPunishes` |
| — | AI evaluation harness | Tested | `go run ./cmd/aieval`: all suites pass on the dev DB and on a freshly seeded DB. Cases are hand-written: regression guard, not a benchmark |

## Frontend

| Area | Status | Notes |
|---|---|---|
| Public, auth, customer, provider and admin pages wired to the real API | Implemented + server-side smoke | Every page returned 200 for its role and redirected correctly for others (curl against the production build) |
| Typecheck, lint, unit tests (41), production build | Tested | Run and passing |
| Browser E2E, accessibility (axe), 360 px layout, reduced motion, CSP | Verified | Playwright against the real API and seeded DB: 85 tests (desktop Chromium + 360 px) passed on three consecutive full local runs after fixing two flaky specs, and 85/85 on Linux in CI. axe finds no serious/critical violations on the scanned pages; no CSP violations; no horizontal overflow; no infinite animation under reduced motion. Not covered: Firefox/WebKit, rendering a real uploaded image |
| Security headers (CSP, nosniff, frame denial, referrer, permissions) on the web app | Tested | `e2e/security.spec.ts`; `/_next/image` refuses remote and localhost URLs (checked with curl) |

## DevOps

| Area | Status | Notes |
|---|---|---|
| Dockerfiles (API, web), compose (dev, prod + Caddy), backups, Makefile | Implemented | Both images **build** in CI and `docker compose config` validates both compose files. The stacks themselves, the backup scripts and the Makefile have not been run (no Docker or make on the dev machine) |
| GitHub Actions CI (backend + Redis, frontend, Playwright E2E, Docker builds) | Verified | All four jobs pass (run 48954764508). The first two runs failed and were fixed: Go 1.27.0 stdlib vulnerabilities (moved to the patched 1.27.5 toolchain), missing generated route types on a fresh checkout, and a font check that assumed Arial on Linux |
| Release/deploy workflow | Implemented | Runs only on `v*` tags; never triggered. Needs a host and secrets |
| Dependabot | Implemented | Active: it opened update PRs right after the first push (left for a human to review) |

## Needs credentials / data

- **Gemini or OpenAI API key** — to exercise LLM paths of all AI features (and model embeddings).
- **Stripe test keys** — to exercise the Stripe adapter and its webhooks.
- **SMTP account** — for real email delivery.
- **Deploy host + DNS + secrets** — for the deploy job.
- **Real usage data** — recommendation quality, forecast accuracy, fraud thresholds and the risk model can only be judged on real traffic; the seeded data is synthetic.

## Known limitations (accepted or deferred)

| Item | Status | Why / what it would take |
|---|---|---|
| AI cost accounting: embedding calls bypass the router, nil-user AI calls have no per-user quota, failed attempts count, monthly budget = daily × 30, 30 s spend cache | Deferred | Bounded by rate limits, caches and the global daily budget. A metering table updated per call (including embeddings) would make it exact |
| Web CSP allows inline scripts | Accepted | Next.js bootstrap scripts are inline; a nonce-based CSP would force every page to render per request |
| No malware scanning of uploads; images not re-encoded | Deferred | Needs object storage with a scanning pipeline |
| Session revocation can lag up to 60 s across several API instances without Redis | Accepted | With Redis (the production setup) it is immediate |
| pgvector column type is fixed when migration 0006 runs | Accepted | A database migrated without the extension keeps `real[]`; converting needs a new migration |
| Unused enum values (`recommendation_events.event = 'book'`, `fraud_flags.subject_type = 'payment'`) | Accepted | Harmless; reserved for future events and rules |
| Observability: no `/metrics`, tracing or alerting; JSON logs only | Not started | Prometheus metrics and OpenTelemetry tracing are the natural next step |
| Email verification and password reset flows | Implemented | Not covered by an automated test (log mailer locally) |
| Firefox and WebKit browsers | Not started | The Playwright suite runs on Chromium only |
