# Development log

A chronological record of what was built, what broke and how it was fixed.
Dates come from the git history (all work landed on 2026-12-12).
Current status lives in [PROJECT_STATUS.md](PROJECT_STATUS.md); design decisions in
[docs/architecture/DECISIONS.md](docs/architecture/DECISIONS.md).

## 1. Foundation and core domain

Commits `372ba53`, `b8bc85c`, `071c070`.

- Built the modular monolith: config, structured logging, error envelope, chi router, pgx pool, and embedded migrations guarded by an advisory lock.
- Auth used Argon2id passwords, short-lived JWT access tokens, rotating refresh tokens with reuse detection, sessions, CSRF double-submit cookies and account lockout.
- Built catalog, providers and availability, the booking state machine, the sandbox payment provider with signed webhooks, idempotency keys, notifications and the demo seed.
- Double booking is prevented by a PostgreSQL exclusion constraint plus a row lock. A concurrency test sends 20 parallel requests for one slot: exactly one succeeds and 19 get `409`.
- Enforced LF line endings (`.gitattributes`) so Windows checkouts do not introduce CRLF changes.

## 2. AI layer, search, recommendations and reviews

Commits `f442e43`, `4d6d26f`.

- Wrote a provider-independent LLM client (Gemini, OpenAI) behind a router. The router handles feature switches, per-user quotas, a global budget, retries, fallback and usage logging.
- A local hashing embedder, with pgvector or a `real[]` fallback, lets every feature run without keys.
- Shipped the assistant, RAG knowledge base, provider BI, description generator, review analyzer and evaluation harness. Each one has a deterministic baseline and labels its output `engine: llm | baseline`.
- Assistant bookings are only *proposed*. A human confirms each one, and it is re-validated against the booking engine at confirm time.

## 3. Support, analytics, fraud, operations; API tests

Commit `31b92fa`.

- Added support tickets with AI triage and disputes decided by admins.
- Analytics has Holt forecasts backtested against a moving-average baseline, plus a logistic cancellation-risk model.
- Fraud rules explain every flag and never act on an account.
- The admin AI console covers usage, settings, evaluation runs, jobs, audit and system.
- Added API tests that run the whole app over HTTP against a fresh database per test.
- **Bug found by the fraud test:** dismissed flags re-opened because `real` scores were compared with float rounding. Fixed with `round(...)::numeric`.
- **Bug found while testing the assistant:** after a "nearest slots" reply, "the 1st one" could select a different slot than the one shown. Each branch now emits its own card, and ordinals index the same list.

## 4. Fixes from frontend integration

Commit `d0a6838`.

- `GET /admin/bookings` returned 500: an unused `$1` had no type, so PostgreSQL could not infer it. It is now cast to `$1::uuid`.
- `POST /provider/services` returned 500 when optional tags were missing. Fixed with `coalesce($n::text[], '{}')`.
- Webhooks for unknown checkout sessions are now acknowledged (200) and recorded, not retried forever.
- Added the `cmd/aieval` CLI. A fresh seed failed the search suite (hit@3 0.667) because no embeddings existed yet, so aieval now backfills embeddings first. A suite whose cases were all skipped reports `skipped`, never a pass with value 0.

## 5. DevOps, OpenAPI and the frontend

Commits `f55cb14`, `87d4206`, `22e8ece`, `c419bb7`, `95132b6`.

- Added the distroless API image, the standalone web image, dev and prod compose files, Caddy, backup and restore scripts, CI and deploy workflows, and Dependabot.
- The OpenAPI 3.1 spec and Postman collection are generated from the live router and Go types. A test fails when a route is undocumented or the files are stale.
- Added the Next.js frontend for customers, providers and admins, wired to the real API.
- **Bug:** expired access tokens were reported as `token_invalid`, so the frontend never refreshed them. The middleware now returns `token_expired`, and a test covers expired, forged and revoked tokens.

## 6. Hardening after the documentation review

Commit `c00e542`.

Writing the database, AI and threat-model references meant reading the code closely, and that surfaced real gaps:

- **Production config.** The sandbox gateway is refused in production unless `ALLOW_SANDBOX_PAYMENTS=true`, the prod compose requires `PAYMENT_GATEWAY`, and the seed refuses to run in production.
- **Privacy.**
  - Uploaded images lose EXIF/XMP/IPTC metadata and any trailing multi-picture data, which may contain GPS.
  - Retention now covers tool calls, recommendation events, dead jobs, webhook payloads and orphan embeddings.
  - Account deletion clears tool-call arguments.
- **AI correctness.**
  - The `search` and `recommendations` admin switches now take effect; before, they did nothing.
  - RAG "not found" answers are labelled `baseline`.
  - Provider-insight number checks now normalise Bangla digits.
  - The cancellation model no longer counts expired requests as cancellations, and it is only used when it beats its baseline.
- **Database.** The public review partial indexes did not match the query predicate, so the planner could not use them. Migration 0007 fixes this.
- **Cost.** Added rate limits on public review insights and on support writes.

## 7. Browser tests, security headers, more tests

This entry covers the work in this commit series.

- **Playwright and axe suite**, run against the real API at desktop width and at 360 px. It uncovered and fixed:
  - buttons with no accessible name on mobile;
  - label and visible-text mismatches;
  - colour-contrast failures, by darkening tokens to reach 4.5:1;
  - a keyboard-unreachable scrolling table.
- **Security headers.** Added a CSP and other security headers to the web app. Zod's JIT probe used `eval`, so Zod now runs in jitless mode and production needs no `'unsafe-eval'`.
- **Flaky tests found on re-run and fixed:**
  - axe sometimes scanned a card mid-fade, measuring a blended colour. The helper now waits for animations to settle.
  - The booking test looked for its booking on page 1 of a list sorted by date, where other future demo bookings could push it off. It now searches by reference.
  - After the fixes, three consecutive full runs passed 85/85.
- **Image optimizer.** `/_next/image` allowed any HTTPS host and `localhost`, so the server could be made to fetch arbitrary URLs. Remote patterns were removed (`next/image` is unused), and the endpoint now answers 400.
- **New tests:** refresh-token reuse revoking the session, login lockout, idempotent booking replay, retention and account deletion, the AI switches, the model baseline gate, and number grounding.
  - The grounding test found that substring matching accepted invented numbers (`25` inside `12500`). Matching is now exact.
  - The sentence splitter broke decimals like `1.5`; fixed.
- **Redis adapters.** Cache, rate limiting and pub/sub now have contract tests that run on both the Redis and the in-memory implementations: miniredis locally, a real Redis service in CI.
  - Fixed a race where a message published right after subscribing could be lost, because go-redis does not wait for the subscription to be confirmed.
- **Dispute briefs** are cached by a hash of their facts instead of being regenerated on every admin view.
- **Operations.**
  - Compose stop grace periods are now longer than the app's shutdown timeout.
  - Every production container's logs are rotated.
  - `/meta` reports the build version.
  - `go.mod` ignores `frontend/` so `go test ./...` does not walk `node_modules`.
- **Documentation.**
  - The learning guide (chapters 00–20) is complete and was updated for every change above.
  - The architecture docs, ADRs, PRD, API contract and threat model were corrected where they disagreed with the code.

## 8. First push and CI

Commits `1e884fa`, `1b6c739`, `ed235fe`.

- Pushed to a private GitHub repository. The first two CI runs failed; each failure was reproduced and fixed:
  - **govulncheck** found more than ten standard-library vulnerabilities in Go 1.27.0, all fixed in 1.27.5. `go.mod` now pins `toolchain go1.27.5`, and CI installs the latest 1.27.x.
  - **Frontend typecheck** failed with `Cannot find name 'LayoutProps'` on a fresh checkout, because Next.js generates route types during `next build`. The failure was reproduced locally by removing the generated types. `npm run typecheck` now runs `next typegen` first.
  - **One E2E check** assumed the Arial font exists. Next.js font fallbacks are `local(Arial)` aliases, and Ubuntu runners do not have Arial. The check now ignores `* Fallback` faces, which are never downloaded.
- Coverage is now measured across packages (`-coverpkg`). Unit tests in one package exercise code in others, so this gives the honest total: 52.0 % of statements.
- Run 48954764508 passed all four jobs: Go (with `-race`, pgvector Postgres 17 and Redis 7), frontend, Playwright 85/85, and the Docker image builds.
- Dependabot opened update PRs straight away. They were left for review, not merged.

## What has not been run

- Compose stacks, the Makefile and the backup scripts: Docker and make were not available on the development machine. CI builds the images and validates the compose files, but does not start the stacks.
- The release/deploy workflow: it runs only on `v*` tags and needs a host and secrets.
- Real LLM providers and Stripe: no credentials were available.
- Firefox and WebKit.
