# ServiceSphere — System Architecture

## 1. Style: modular monolith

One Go binary (`cmd/api`) exposes the REST API and, optionally, runs background workers in-process. A second entry point (`cmd/worker`) runs only workers so they can be scaled separately later. Modules communicate through Go interfaces and through **domain events** stored in PostgreSQL (transactional outbox). No microservices: the team size, data consistency needs (booking ⇄ payment) and learning goals all favour one deployable unit with clear internal boundaries.

```mermaid
flowchart LR
    subgraph Browser
      UI[Next.js frontend<br/>React + Tailwind + Motion]
    end
    UI -- "/api/* (rewrite, same-site cookies)" --> API
    subgraph Go["Go modular monolith (cmd/api)"]
      API[HTTP layer<br/>chi router + middleware]
      API --> AUTH[auth]
      API --> CAT[catalog + search]
      API --> BOOK[booking]
      API --> PAY[payment]
      API --> REV[review]
      API --> SUP[support]
      API --> ANA[analytics + forecast]
      API --> ADM[admin]
      API --> AI[ai: assistant, rag, agent tools]
      BOOK --> EVT[(outbox_events)]
      PAY --> EVT
      REV --> EVT
      EVT --> DISP[event dispatcher]
      DISP --> JOBS[(jobs queue)]
      JOBS --> WRK[job workers]
      WRK --> NOTIF[notification]
      WRK --> EMB[embedding indexer]
      WRK --> RA[review analyzer]
      WRK --> FRAUD[fraud rules]
    end
    Go --> PG[(PostgreSQL 17<br/>+ pgvector, pg_trgm, btree_gist)]
    Go --> RD[(Redis<br/>cache, rate limit, pub/sub)]
    AI --> LLM{{LLM / embedding providers<br/>Gemini · OpenAI · local baseline}}
    PAY --> PSP{{Payment gateway<br/>sandbox · Stripe}}
    NOTIF --> SMTP{{SMTP / log mailer}}
```

## 2. Layers inside every module

```
HTTP handler  ──►  Service (business rules)  ──►  Repository (SQL via pgx)  ──►  PostgreSQL
   │ decode/validate     │ authorization, state machine,     │ queries, transactions
   │ map errors → HTTP   │ events, no *http.Request          │ no business decisions
```

Rules (enforced by code review, documented in DECISIONS.md):

1. Handlers parse input, call one service method, write the response. No SQL, no business rules.
2. Services receive a `context.Context` and an `auth.Principal` (who is acting), never an `*http.Request`.
3. Repositories return domain structs and `apperr` errors (`NotFound`, `Conflict`); they never decide permissions.
4. AI code calls services/tools that enforce the same rules as the REST API — the LLM never touches the database directly.

## 3. Package layout (package-by-feature)

```
cmd/
  api/          HTTP server (+ in-process workers when WORKERS_ENABLED=true)
  worker/       workers only
  migrate/      apply / inspect migrations
  seed/         demo data (clearly labelled demo accounts)
  aieval/       offline AI evaluation report
  healthcheck/  tiny HTTP probe used by the container HEALTHCHECK (distroless has no curl)
internal/
  app/          composition root: builds every dependency once (manual DI)
  platform/     cross-cutting infrastructure
    config/ database/ cache/ httpx/ middleware/ logger/ ratelimit/ validate/ apperr/ mailer/ storage/
    idempotency/ pubsub/ reqctx/
  auth/         passwords, JWT, sessions, refresh rotation, email/password tokens, RBAC
  user/         profiles, admin user management, account deletion
  catalog/      categories, services, images, favourites
  provider/     provider profiles, verification, availability rules/exceptions
  booking/      slot engine, state machine, booking service
  payment/      gateway interface, sandbox + stripe adapters, webhooks, refunds, reconciliation
  review/       reviews, responses, reports, moderation
  notification/ in-app notifications, live stream, email jobs
  support/      tickets, messages, disputes
  analytics/    dashboards, statistical forecasting, churn, cancellation model
  fraud/        explainable rules, risk scores, flags for human review (never auto-bans)
  ops/          admin overview, AI settings, evaluation runs, announcements, job inspection
  audit/        audit log writer/reader
  events/       transactional outbox + dispatcher
  jobs/         Postgres job queue (SKIP LOCKED), retries, dead-letter, scheduler
  search/       hybrid keyword + vector search with rank fusion
  recommendation/ content, collaborative, popularity, hybrid
  ai/
    llm/          provider-neutral LLM interface; gemini, openai adapters; router with fallback; usage + quota
    embedding/    embedder interface; gemini, openai, local hashing embedder
    embedding/    also the vector store: pgvector when installed, real[] + Go cosine fallback otherwise
    rag/          ingestion, chunking, retrieval, grounded answers with citations
    agent/        tool registry, schemas, validation, authorization, bounded execution loop, pending actions
    assistant/    customer assistant orchestration (LLM mode + deterministic baseline mode)
    nlp/          deterministic NLP: tokeniser, date/time parser (EN + BN), sentiment lexicon, intent rules
    reviewai/ supportai/ descgen/ bizai/   feature-specific AI services (reviews, support triage,
                  description generator, provider business insights)
    eval/         evaluation datasets + metrics
  server/       router wiring
migrations/     numbered SQL files, embedded into the binary
frontend/       Next.js application
```

## 4. Request lifecycle

```mermaid
sequenceDiagram
    participant B as Browser
    participant N as Next.js (rewrite)
    participant M as Middleware chain
    participant H as Handler
    participant S as Service
    participant R as Repository
    participant DB as PostgreSQL
    B->>N: POST /api/v1/bookings (cookies + X-CSRF-Token + Idempotency-Key)
    N->>M: proxied request
    M->>M: RequestID → RealIP → Logger → Recover → SecurityHeaders → CORS → BodyLimit → RateLimit
    M->>M: Authenticate (JWT from cookie/Bearer) → CSRF check → RequireRole(customer)
    M->>H: request + Principal in context
    H->>H: decode JSON, validate
    H->>S: CreateBooking(ctx, principal, input)
    S->>R: BEGIN; lock provider row; check slot; INSERT booking; INSERT history; INSERT outbox event; COMMIT
    R->>DB: SQL (exclusion constraint is the final guard)
    S-->>H: Booking
    H-->>B: 201 {"data": {...}}
```

## 5. Data consistency and concurrency

* **Booking overlap**: `EXCLUDE USING gist (provider_id WITH =, tstzrange(starts_at, ends_at) WITH &&) WHERE (status in active set)`. Application code also takes `SELECT … FOR UPDATE` on the provider row so slot validation and insert are serialized per provider; the constraint catches anything the application misses (SQLSTATE `23P01` → HTTP 409).
* **Events**: services insert `outbox_events` rows in the same transaction as the state change. A dispatcher turns events into jobs (`jobs` table) with a unique `(event_id, handler)` key, so a crash can never lose or duplicate an event's side effects beyond at-least-once execution of idempotent handlers.
* **Payments**: idempotency keys on initiation, `UNIQUE(gateway, event_id)` on webhook events, state transitions guarded by `WHERE status = expected`.

## 6. AI architecture

```mermaid
flowchart TB
    F[Feature service<br/>assistant · rag · reviewai · supportai · describe · insights] --> R[llm.Router]
    R -->|quota ok + provider configured| P1[Gemini adapter]
    R -->|fallback| P2[OpenAI adapter]
    R -->|no provider / error / quota exceeded| BL[Deterministic baseline<br/>in the feature itself]
    R --> U[(ai_usage_logs)]
    F --> V[structured-output validation<br/>JSON schema + business checks]
    A[agent executor] --> T[tool registry]
    T -->|principal from session, never from LLM| SVC[domain services]
    T --> AL[(ai_tool_calls audit)]
    T -->|create/cancel booking| PA[(ai_pending_actions)<br/>human confirmation]
    RAG[rag retriever] --> VS[embedding store: pgvector or real[] fallback] & FTS[Postgres full-text]
```

Principles:

1. **Deterministic core.** Availability, prices, permissions, booking and payment state are computed by Go code. The model can *propose*; the backend *decides*.
2. **Every AI feature has a baseline** that runs without API keys (lexicon sentiment, keyword intent rules, hashing embeddings, extractive RAG, template descriptions, rule-based insights). Responses carry `"engine": "llm" | "baseline"` so the UI and the evaluation report never confuse the two.
3. **Provider-neutral.** Features depend on `llm.Client` and `embedding.Embedder`; adapters live in one place.
4. **Budgeted.** Per-user daily request/token quotas, a global daily cost cap, timeouts, retries with backoff, and usage logging with cost estimates.
5. **Untrusted text stays data.** Review, ticket and triage text is wrapped in `<<<` … `>>>` delimiters; RAG passages are numbered and the system prompt says they are data, not instructions; tool arguments are schema-validated; identity for tool calls comes from the authenticated session; and LLM output is validated (JSON schema, grounding checks) before use. See `docs/security/THREAT_MODEL.md` for what this does and does not stop.

## 7. Deployment topology

```
                    Internet
                       │ HTTPS
              ┌────────┴────────┐
              │      caddy      │  automatic TLS, HSTS
              └───┬─────────┬───┘
   /api/*, /uploads/*        │ everything else (compressed)
                  │     ┌────┴─────┐
                  │     │   web    │  Next.js standalone :3000
                  │     └──────────┘
           ┌──────┴──────┐    ┌──────────┐
           │     api     │───►│  redis   │  rate limits, cache, pub/sub
           └──────┬──────┘    └──────────┘
           ┌──────┴──────┐
           │   worker    │  jobs, outbox, scheduler (WORKERS_ENABLED on the api is false)
           └──────┬──────┘
           ┌──────┴──────┐   backup service: daily pg_dump → backups volume
           │  postgres   │   pgvector image (the extension is optional; see ADR-013)
           └─────────────┘
```

Docker Compose files: `docker-compose.yml` (development: postgres, redis, mailpit, migrate, api, worker, web, and a `demo` profile with the seeder) and `deploy/docker-compose.prod.yml` (Caddy, internal network, backups). CI/CD: `.github/workflows/ci.yml` and `deploy.yml`.
