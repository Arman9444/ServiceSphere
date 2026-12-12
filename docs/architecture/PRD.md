# ServiceSphere — Product Requirements Document

> Find Services. Book Smarter. Experience Intelligence.

## 1. Problem

Finding a trustworthy local service professional (AC technician, electrician, cleaner, tutor, laptop repair) is slow and unreliable:

* Customers describe **problems** ("my AC is noisy and not cooling"), but marketplaces expect **category names** ("AC servicing").
* Availability is usually negotiated over the phone; double bookings and no-shows are common.
* Small providers have no tooling: no calendar, no earnings view, no insight into what customers complain about.
* Platform operators lack tools to spot fraud (fake reviews, cancellation abuse) and to triage support load.

ServiceSphere is a service-booking platform where deterministic business logic (scheduling, payments, permissions) is the backbone and AI is used where it genuinely helps: understanding problems, retrieving knowledge, summarising feedback, and surfacing risk.

## 2. Personas and roles

| Role | Goal | Key screens |
|---|---|---|
| **Customer** | Solve a problem quickly with a trusted provider at a known price and time | Discover, service detail, booking flow, bookings, assistant, favourites, notifications, settings |
| **Provider** | Fill their calendar with good customers, get paid, improve reputation | Workspace dashboard, services, availability, bookings, reviews, analytics, AI insights, verification |
| **Administrator** | Keep the marketplace safe, fair and healthy | Overview, users, verification queue, bookings, payments, refunds, disputes, moderation, support, fraud, AI settings, knowledge base, audit log, jobs |

Each user account has exactly one role. Authorization is enforced on the server for every request (role check **and** resource ownership check).

## 3. Core user journeys

### J1 — Customer: problem → booked appointment
1. Customer types "laptop gets very hot and shuts down" on the landing page.
2. Hybrid search (keyword + semantic) returns *Laptop cooling & repair* services with explanations ("matched: laptop, overheating ≈ hot").
3. Customer opens a service, picks a date, sees **real** free slots computed from provider working hours, exceptions and existing bookings.
4. Customer books → booking `pending`. Provider receives an in-app + email notification.
5. Provider accepts → booking `accepted`; customer is asked to pay.
6. Customer pays through the payment gateway (sandbox in development). The gateway webhook marks the payment `succeeded`, booking becomes `confirmed`.
7. Provider starts and completes the job. Customer leaves a review. AI analyses sentiment/aspects in the background.

### J2 — Customer: conversational booking
1. "I need an electrician tomorrow afternoon."
2. Assistant extracts intent (book), service (electrical), date (tomorrow), window (12:00–17:00).
3. Assistant calls `search_services` and `check_availability` tools (deterministic backend code), shows service cards and valid slots.
4. Customer picks a slot; assistant prepares a booking **proposal**. Nothing is created until the customer presses *Confirm*, which calls the normal booking API with the normal validation.

### J3 — Provider onboarding
Register as provider → submit verification documents → admin approves → create services (AI description helper) → set weekly hours and holidays → services go live in search.

### J4 — Cancellation and refund
Customer cancels a confirmed booking. Cancellation policy (deterministic) computes refund: ≥24h before start → 100%, <24h → 50%, provider-initiated → 100%. Refund is executed through the gateway; disputes always go to a human admin.

### J5 — Admin trust & safety
Fraud rules flag patterns such as "6+ bookings within one hour" (`booking_velocity`) or "4+ cancellations in 30 days" (`customer_cancellation_abuse`). Admin reviews evidence and dismisses or confirms; no automatic bans.

## 4. Functional requirements (summary)

| Area | Requirements |
|---|---|
| Auth | Register, login, logout (single/all sessions), refresh token rotation with reuse detection, email verification, password reset, change password, session list, account status (active/suspended/deleted) |
| Profiles | Customer profile (city, address, language), provider profile (business, bio, service area, timezone, verification status), account deletion (anonymisation) |
| Catalog | Category tree, provider services (title, description, price, duration, location type, city, tags, images, status), moderation |
| Search | Keyword (full-text + trigram), semantic (embeddings), hybrid fusion, filters (category, city, price, rating, date availability), sorting, explanations, search history |
| Availability | Weekly working hours per weekday, date exceptions (day off / custom hours), lead time, slot generation per service duration |
| Booking | State machine (pending, accepted, rejected, confirmed, in_progress, completed, cancelled, disputed, expired), history, reschedule, cancel with policy, expiry jobs, double-booking prevention |
| Payments | Gateway abstraction (sandbox + Stripe adapter), checkout initiation with idempotency keys, signed webhooks with dedupe, refunds, reconciliation job, invoices |
| Reviews | One review per completed booking, 1–5 rating, provider response, reports, moderation, aggregated ratings |
| Favourites | Providers and services |
| Notifications | In-app (with live stream), email (SMTP or log mailer) via background jobs |
| Support | Tickets with messages, AI triage, disputes linked to bookings, admin resolution |
| Analytics | Customer, provider and admin dashboards; forecasts clearly labelled as predictions |
| Admin | User management, verification, moderation, refunds, disputes, fraud flags, announcements, audit log, AI settings, knowledge base, background job monitor |
| AI | 12 feature areas (see `docs/ai/AI_FEATURES.md`) |

## 5. Non-functional requirements

| Category | Target |
|---|---|
| Correctness | No two active bookings for one provider may overlap — enforced by the database, not only by application code |
| Security | OWASP ASVS L1 baseline, server-side authorization on every endpoint, Argon2id passwords, HttpOnly cookies + CSRF, rate limits, audit logs, no secrets in repo |
| Performance | p95 < 150 ms for cached/simple reads, < 400 ms for search on a laptop-sized dataset; measured with Go benchmarks and a load script |
| Availability | Graceful shutdown, health/readiness probes, background jobs survive restarts (Postgres-backed queue) |
| Degradation | App works **without** AI API keys (deterministic baselines) and **without** Redis (in-memory rate limit, no cache) |
| Privacy | Minimal personal data sent to model providers; usage logs (`ai_usage_logs`) store metadata, not prompts. Assistant conversations are stored so the customer can continue them (deleted with the account); tool-call audit rows keep their arguments for 90 days and lose them on account deletion |
| Accessibility | WCAG 2.1 AA contrast, keyboard navigation, `prefers-reduced-motion` respected |
| Maintainability | Modular monolith, package-per-feature, tests at unit/integration/API level, documented decisions |
| Observability | Structured JSON logs with request IDs, AI usage logs, job metrics, `/readyz` |

## 6. Out of scope (documented, not silently dropped)

* Native mobile apps (responsive web only).
* Real-money payment processing in this repository (Stripe adapter is implemented but needs the owner's keys; local development uses the sandbox gateway).
* Live chat between customer and provider (support tickets + notifications only).
* Multi-currency settlement and tax calculation (single currency, BDT, integer minor units).
