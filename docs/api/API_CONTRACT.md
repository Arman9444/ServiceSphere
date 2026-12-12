# ServiceSphere API contract (v1)

This is the human-readable contract between the Go API and the Next.js frontend.
The machine-readable version is `api/openapi.yaml` (OpenAPI 3.1, served at `/api/openapi.yaml`, UI at `/api/docs`), with a matching Postman collection in `api/postman_collection.json`. Both are **generated** from the router and the Go types by `UPDATE_OPENAPI=1 go test ./internal/server -run TestOpenAPI`; the same test fails in CI when a route is undocumented or the files are stale.
When this page and the code disagree, the Go handler is the source of truth — fix the docs.

Base path: `/api/v1`. All bodies are JSON unless stated otherwise.

## Conventions

| Topic | Rule |
|---|---|
| Success envelope | `{"data": <payload>}`; lists add `"meta": {"page", "page_size", "total", ...}` |
| Error envelope | `{"error": {"code": "slot_unavailable", "message": "human text", "fields": {"email": "..."}, "request_id": "..."}}` |
| Status codes | 400 malformed, 401 unauthenticated, 403 forbidden/csrf, 404, 409 conflict, 422 validation (`fields` filled), 429 rate limited, 5xx |
| Pagination | `?page=1&page_size=20` (max 100) |
| IDs | UUID strings |
| Money | integer **poisha** (`*_cents` fields; 100 poisha = 1 BDT). Format in UI as `৳1,500` |
| Time | RFC 3339 with offset. Provider schedules are in the provider's timezone (default `Asia/Dhaka`) |
| Auth (browser) | Cookies set by login: `ss_access` (HttpOnly), `ss_refresh` (HttpOnly, path `/api/v1/auth`), `ss_csrf` (readable) |
| CSRF | Every non-GET request with cookies must send header `X-CSRF-Token: <value of ss_csrf cookie>`. `GET /auth/csrf` issues one if missing |
| Token refresh | On 401 with code `token_expired`, call `POST /auth/refresh` once, then retry. If refresh fails → logged out. A 401 `token_invalid` (bad signature, malformed token) or `unauthorized` (no token) means: do not retry, sign in again |
| Idempotency | `POST /bookings` and `POST /bookings/{id}/payments` accept `Idempotency-Key: <uuid>`; a replay returns the stored response with header `Idempotent-Replayed: true` |
| AI responses | Every AI payload carries `"engine": "llm" | "baseline"` so the UI can label it honestly ("AI" vs "Smart rules") |

Roles: `customer`, `provider`, `admin`. The server enforces every rule; the UI hides what a role cannot do but never relies on that.

Go types referenced below live in the named files; their `json:"..."` tags are the field names.

---

## 1. Implemented and smoke-tested

### Meta & health
- `GET /healthz`, `GET /readyz` (outside `/api/v1`)
- `GET /meta` → `{name, version, environment, payment_gateway, currency, redis, ai: {...}}`

### Auth — `internal/auth/handler.go`
| Method | Path | Body | Notes |
|---|---|---|---|
| POST | `/auth/register` | `{email, password, full_name, role: "customer"|"provider", business_name?, city?, phone?}` | password ≥10 chars, letters + digit/symbol. Provider needs `business_name`. Sets cookies, returns `{user, session_id}` |
| POST | `/auth/login` | `{email, password}` | `{user, session_id}`; 401 `invalid_credentials`, 429 `account_locked` |
| POST | `/auth/refresh` | – | rotates refresh cookie |
| POST | `/auth/logout` | – | |
| POST | `/auth/logout-all` | – | |
| GET | `/auth/me` | – | `{user, session_id}` (`user.role`, `user.email_verified_at`, ...) |
| GET | `/auth/csrf` | – | sets `ss_csrf` |
| POST | `/auth/verify-email` | `{token}` | |
| POST | `/auth/resend-verification` | – | |
| POST | `/auth/forgot-password` | `{email}` | always 200 |
| POST | `/auth/reset-password` | `{token, password}` | |
| POST | `/auth/change-password` | `{current_password, new_password}` | other sessions revoked |
| GET | `/auth/sessions` | – | list of sessions (`current` flag) |
| DELETE | `/auth/sessions/{id}` | – | |

Demo accounts (seed): password `ServiceSphere#2026` — `admin@demo.servicesphere.local`, customers `ayesha@`, `rafi@`, ... providers `coolbreeze@`, `techmedic@`, `voltfix@` ... (all `@demo.servicesphere.local`; see `cmd/seed/data.go`).

### Profile — `internal/user/user.go`
- `GET /me/profile`, `PATCH /me/profile` (`{full_name?, phone?, city?, address?, preferred_language?: "en"|"bn"}`), `POST /me/delete-account {password}`
- Admin: `GET /admin/users?q&role&status`, `GET /admin/users/{id}`, `PATCH /admin/users/{id}/status {status: active|suspended, reason}`

### Catalog — `internal/catalog/catalog.go` (`Category`, `Listing`, `Image`)
- `GET /categories`
- `GET /services/{idOrSlug}` → `Listing`
- Provider workspace: `GET|POST /provider/services`, `GET|PATCH|DELETE /provider/services/{id}`, `POST /provider/services/{id}/images` (multipart `file`, `alt_text`), `DELETE /provider/services/{id}/images/{imageId}`
- Favourites (customer): `GET /me/favorites` → `{services: Listing[], providers: Profile[]}`, `PUT|DELETE /me/favorites/{service|provider}/{id}`
- Admin: `GET /admin/categories` (includes inactive categories), `POST /admin/categories`, `PUT|DELETE /admin/categories/{id}`, `GET /admin/services?status&q`, `PATCH /admin/services/{id}/moderation {status: active|suspended, note}`

### Providers — `internal/provider/provider.go` (`Profile`, `WeeklyRule`, `Exception`, `Document`)
- `GET /providers?q&city&category&verified&sort`, `GET /providers/compare?ids=a,b,c`, `GET /providers/{idOrSlug}`, `GET /providers/{id}/availability`
- Workspace: `GET|PATCH /provider/profile`, `GET|PUT /provider/availability` (`{rules: [{weekday 0=Sun, start "09:00", end "13:00"}]}`), `POST /provider/availability/exceptions {date, kind: unavailable|custom_hours, start?, end?, note?}`, `DELETE /provider/availability/exceptions/{id}`, `GET|POST /provider/verification` (multipart `file`, `document_type`), `GET /provider/verification/{id}/file`
- Admin: `GET /admin/verifications`, `GET /admin/verifications/documents/{id}/file`, `POST /admin/providers/{id}/verification {decision: approve|reject, note}`

### Booking — `internal/booking/service.go` (`Booking` includes `allowed_actions: string[]`, `payment_status`, `has_review`)
- Public: `GET /services/{id}/slots?date=YYYY-MM-DD` → `{date, timezone, slots: [{start, end}]}`; `GET /services/{id}/next-available` → first day with slots
- `POST /bookings` (customer, `Idempotency-Key`) `{service_id, starts_at, address, customer_notes}` → 201 `Booking`; 409 `slot_unavailable`
- `GET /bookings?status=pending,accepted&from&to&q&page` (role-scoped), `GET /bookings/{id}`, `GET /bookings/{id}/history`
- `POST /bookings/{id}/status {status: accepted|rejected|in_progress|completed, reason?}` (provider/admin per state machine)
- `POST /bookings/{id}/cancel {reason}` → refund per policy (confirmed: ≥24h 100%, <24h 50%; provider/admin cancel 100%)
- `POST /bookings/{id}/reschedule {starts_at}` (customer)
- Admin: `GET /admin/bookings?status&q&page`

Status flow: `pending → accepted → (payment) confirmed → in_progress → completed`, side exits `rejected`, `cancelled`, `expired`, `disputed`.
Use `allowed_actions` from the API to render buttons.

### Payments — `internal/payment/service.go` (`Payment`, `Refund`)
- `POST /bookings/{id}/payments` (customer, accepted bookings, `Idempotency-Key`) → `Payment` with `checkout_url`
  - Sandbox mode: `checkout_url` = `http://localhost:3000/pay/sandbox/{session_id}` — **the frontend must implement this page**
- `GET /payments/sandbox/sessions/{session}` → session details (amount, booking reference, status)
- `POST /payments/sandbox/sessions/{session}/complete {outcome: succeed|fail}` → `{status: "processing"}`; webhook confirms the booking within ~1–3 s (poll `GET /bookings/{id}`)
- `GET /payments`, `GET /payments/{id}`, `GET /bookings/{id}/invoice`
- `GET /provider/earnings?from&to` → totals + per-month
- Admin: `GET /admin/payments?status`, `GET /admin/refunds?status`, `POST /admin/refunds/{id}/decision {decision: approve|reject, note}`

### Notifications — `internal/notification/notification.go`
- `GET /me/notifications?unread=true&page` → items `{id, type, title, body, data: {link, booking_id...}, read_at, created_at}`, `meta.unread`
- `GET /me/notifications/stream` — Server-Sent Events: `event: notification` with JSON item; heartbeats as comments
- `POST /me/notifications/{id}/read`, `POST /me/notifications/read-all`

---

## 2. AI, discovery, support and operations modules

These modules are implemented and covered by the API tests in `internal/server/server_test.go` (see `PROJECT_STATUS.md` for what is verified and what still needs credentials).

### Search & discovery
`GET /services` (public) — list / search active services.

Query: `q`, `category` (slug), `city`, `min_price_cents`, `max_price_cents`, `min_rating`, `location_type` (`customer_site|provider_site|online`), `provider_id`, `sort` (`relevance` default when q, else `popular` | `rating` | `price_asc` | `price_desc` | `newest`), `mode` (`hybrid` default | `keyword` | `semantic`), `page`, `page_size`.

```json
{
  "data": [
    { "...Listing fields...": "",
      "relevance": { "score": 0.83, "matched": ["keyword", "semantic"],
                     "reasons": ["Title matches \"overheating\"", "Similar in meaning to your request"] } }
  ],
  "meta": { "page": 1, "page_size": 20, "total": 7, "mode": "hybrid", "engine": "baseline",
            "understood": { "category": "laptop-repair", "city": "Dhaka", "max_price_cents": 200000,
                            "terms": ["laptop", "overheating"] } }
}
```
`relevance` is `null` when no `q`. `understood` shows filters inferred from natural language (e.g. "AC not cooling in Mirpur under 2000 taka") — the UI should show them as removable chips.

`GET /search/suggest?q=lap` → `{data: {services: [{id, slug, title}], categories: [{slug, name}], providers: [{slug, business_name}]}}`

`GET /me/search-history` (any logged-in) → `[{query, created_at}]`; `DELETE /me/search-history`.

### Recommendations
`GET /recommendations?limit=12&service_id=` (auth optional; with `service_id` → "similar services")
```json
{ "data": [ { "service": { "...Listing" : "" }, "score": 0.71, "strategy": "content|collaborative|popularity|hybrid",
              "reasons": ["Because you booked AC Repair", "Popular in Dhaka this month"] } ],
  "meta": { "strategy": "hybrid", "cold_start": false } }
```
`POST /recommendations/events {service_id, event: "impression"|"click", strategy, position}` (authenticated) → 204.

### Reviews
Review object:
```json
{ "id": "", "booking_id": "", "service_id": "", "service_title": "", "provider_id": "", "provider_name": "",
  "customer_name": "Ayesha R.", "rating": 5, "comment": "", "status": "published|hidden|flagged",
  "provider_response": null, "responded_at": null, "created_at": "",
  "analysis": { "sentiment": "positive", "score": 0.7, "aspects": [{"aspect": "punctuality", "sentiment": "negative", "score": -0.6, "evidence": "arrived 2 hours late"}], "topics": ["cooling"], "is_complaint": false, "engine": "baseline" } }
```
(`analysis` may be null until the analyzer job runs; customer names are shortened to first name + initial publicly.)

- `GET /services/{id}/reviews?sort=recent|rating_high|rating_low&page` (public)
- `GET /providers/{id}/reviews?page` (public)
- `GET /providers/{id}/review-insights` (public) →
```json
{ "data": { "engine": "baseline", "rating_avg": 4.4, "rating_count": 38, "distribution": {"1":1,"2":2,"3":3,"4":10,"5":22},
  "sentiment": {"positive": 30, "neutral": 5, "negative": 3},
  "aspects": [{"aspect": "quality", "score": 0.62, "mentions": 21, "label": "strength"},
              {"aspect": "punctuality", "score": -0.35, "mentions": 9, "label": "weakness"}],
  "top_complaints": [{"topic": "late arrival", "count": 6}], "top_praise": [{"topic": "cooling restored", "count": 12}],
  "summary": "Customers praise ... but several mention late arrival.",
  "trend": [{"month": "2026-08", "avg_rating": 4.1, "net_sentiment": 0.3, "count": 6}],
  "generated_at": "" } }
```
- `POST /bookings/{id}/review` (customer, booking `completed`, once) `{rating, comment}` → 201 Review
- `POST /reviews/{id}/response` (owning provider) `{body}`
- `POST /reviews/{id}/report` (any logged-in) `{reason}`
- `GET /me/reviews` (customer), `GET /provider/reviews?page` (provider, includes hidden flag)
- Admin: `GET /admin/reviews?status=flagged|hidden|published&reported=true`, `PATCH /admin/reviews/{id}/moderation {status: published|hidden, note}`

### Support tickets (AI triage)
Ticket object: `{id, reference, subject, status: open|pending|resolved|closed, category, urgency: low|medium|high|critical, department, booking_id, requester_name, assignee_id, ai_summary, ai_engine, duplicate_of, last_message_at, created_at, messages?: [{id, author_role, author_name, body, is_internal, created_at}]}`

- `POST /support/tickets {subject, body, booking_id?}` → 201 Ticket (category/urgency/department filled by triage; duplicates linked)
- `GET /support/tickets?status&page` (own), `GET /support/tickets/{id}`, `POST /support/tickets/{id}/messages {body}`
- Admin: `GET /admin/tickets?status&urgency&category&department&q&page`, `GET /admin/tickets/{id}` (adds `ai: {summary, suggested_reply, duplicates: [{id, reference, subject, similarity}], engine}`),
  `PATCH /admin/tickets/{id} {status?, urgency?, category?, department?, assignee_id?, unassign?: bool}` (`unassign: true` clears the assignee), `POST /admin/tickets/{id}/messages {body, internal}`, `POST /admin/tickets/{id}/suggest-reply` → `{engine, reply}` (draft only; an admin must send it)

### Disputes (human decides money)
Dispute object: `{id, booking_id, booking_reference, service_title, customer_name, provider_name, amount_paid_cents, reason, details, status: open|under_review|resolved_refund|resolved_no_refund, resolution_note, refund_id, created_at, decided_at, provider_response?}`

- `POST /bookings/{id}/dispute {reason: no_show|poor_quality|incomplete_work|overcharged|damage|other, details}` (customer; booking `in_progress` or `completed` within 7 days) → 201
- `GET /disputes` (customer/provider own), `GET /disputes/{id}`
- `POST /disputes/{id}/response {body}` (provider)
- Admin: `GET /admin/disputes?status`, `GET /admin/disputes/{id}` (adds `ai_brief`: neutral summary + evidence list, labelled advisory), `POST /admin/disputes/{id}/review` (→ under_review), `POST /admin/disputes/{id}/resolution {outcome: refund|no_refund, refund_percent: 1..100, note}` → booking `cancelled` (refund) or `completed` (no refund)

### Dashboards & analytics
- `GET /me/dashboard` (customer) → `{counts: {upcoming, completed, cancelled, total}, upcoming: Booking[≤5], spend_cents_total, spend_by_month: [{month, cents}], top_categories: [{name, count}], pending_reviews: Booking[]}`
- `GET /provider/dashboard` → `{kpis: {revenue_cents_30d, revenue_change_pct, bookings_30d, pending_requests, completion_rate, cancellation_rate, rating_avg, repeat_customer_rate}, revenue_series: [{date, cents}], upcoming: Booking[], top_services: [{service_id, title, bookings, revenue_cents}], peak_hours: [{weekday, hour, count}]}`
- `GET /provider/analytics?weeks=26` →
```json
{ "data": {
  "history": [{"week_start": "2026-06-01", "bookings": 4, "revenue_cents": 600000}],
  "forecast": {"method": "holt_linear+weekday_seasonality", "kind": "predicted", "horizon_weeks": 8,
               "points": [{"week_start": "", "bookings": 5.2, "lower": 3.1, "upper": 7.4, "revenue_cents": 780000}],
               "backtest": {"mape": 0.21, "baseline_mape": 0.34, "baseline": "moving_average_4"}},
  "cancellation_risk": [{"booking_id": "", "reference": "", "starts_at": "", "probability": 0.42, "factors": ["Booked < 24h ahead", "Customer cancelled 2 of last 4"]}],
  "churn_risk": [{"customer_name": "Rafi H.", "last_booking_at": "", "bookings": 3, "probability": 0.67, "reason": "No booking for 74 days vs usual 21-day gap"}],
  "service_performance": [{"service_id": "", "title": "", "bookings": 0, "revenue_cents": 0, "cancellation_rate": 0, "rating_avg": 0}],
  "model": {"name": "cancellation_logreg", "version": 3, "auc": 0.71, "trained_at": "", "samples": 320} } }
```
  Every forecast point is predicted; `history` is actual. The UI must visually separate them (solid vs dashed + band).
- `GET /provider/insights` → `{engine, generated_at, insights: [{kind: "opportunity"|"risk"|"info", title, detail, metric, value, evidence: string[]}]}`
- `POST /provider/insights/ask {question}` → `{engine, answer, facts: [{label, value}], tools_used: [string]}` (BI assistant; only the provider's own data)
- `GET /admin/dashboard` → `{kpis: {gmv_cents_30d, platform_fee_cents_30d, bookings_30d, active_customers_30d, active_providers, pending_verifications, open_disputes, open_tickets, open_fraud_flags, pending_refunds}, gmv_series: [{date, cents}], bookings_by_status: [{status, count}], top_categories: [{name, bookings, gmv_cents}], signups_series: [{date, customers, providers}]}`
- `GET /admin/forecast?weeks=8` → platform demand forecast `{history, forecast, by_category: [{category, next_week_bookings}]}` (same point shape as provider)

### Fraud & anomaly flags (human review, never auto-ban)
Flag: `{id, subject_type: user|provider|review|payment, subject_id, subject_label, rule, severity: low|medium|high, score, details: {explanation, evidence: [...]}, status: open|dismissed|confirmed, review_note, reviewed_at, created_at}`
- `GET /admin/fraud/flags?status=open&severity&page`, `PATCH /admin/fraud/flags/{id} {status: dismissed|confirmed, note}`, `POST /admin/fraud/scan` → 202 `{job_id}`

### AI assistant (customers; function calling with confirmation)
- `POST /assistant/conversations` → `{id, title, created_at}`; `GET /assistant/conversations`; `GET /assistant/conversations/{id}` → `{id, title, messages: [{id, role: user|assistant, content, cards, created_at}]}`; `DELETE /assistant/conversations/{id}`
- `POST /assistant/conversations/{id}/messages {content}` with `Accept: text/event-stream` → SSE events:
  - `meta` `{engine, language: "en"|"bn"}`
  - `tool` `{name, status: "running"|"done"|"error", summary}`
  - `token` `{text}` (append to the assistant bubble)
  - `card` `{type: "services"|"providers"|"slots"|"booking"|"bookings"|"comparison", data}` (data = arrays of the API objects above; slots: `{service_id, date, timezone, slots: [{start,end}]}`)
  - `action` `{id, kind: "create_booking"|"cancel_booking", summary, params, expires_at}` → render a confirmation card
  - `done` `{message_id}`; `error` `{code, message}`
  Without the SSE Accept header the endpoint returns the final message JSON `{data: {message, cards, actions}}`.
- `POST /assistant/actions/{id}/confirm` → `{data: {status: "executed", result: Booking}}` (re-validated server-side; 409 if slot gone); `POST /assistant/actions/{id}/cancel`

### Knowledge assistant (RAG)
- `POST /knowledge/ask {question}` (auth optional; visibility by role) → `{engine, answer, found: bool, citations: [{n, document_id, title, source, snippet, score}]}` — answer text references `[1]`, `[2]`; when `found=false` the answer says the policy does not cover it.
- Admin: `GET /admin/knowledge/documents`, `POST /admin/knowledge/documents {title, source, content, visibility: public|customer|provider|admin}`, `PUT /admin/knowledge/documents/{id}`, `DELETE /admin/knowledge/documents/{id}`, `POST /admin/knowledge/reindex` → 202

### AI service description generator (provider)
- `POST /provider/ai/service-description {title, category_id, highlights: string[], duration_minutes?, price_cents?, location_type?, tone: "professional"|"friendly", language: "en"|"bn"}` → `{engine, description, seo_title, seo_description, tags: string[], warnings: string[]}` — never invents certifications; provider must review before saving.

### Admin AI & operations
- `GET /admin/ai/overview` → `{providers: {chat: "gemini"|"openai"|"none", embeddings: "gemini"|"openai"|"local"}, usage_today: {requests, tokens, cost_usd}, usage_series: [{date, requests, tokens, cost_usd, fallbacks}], by_feature: [{feature, requests, llm, baseline, errors}], review_sentiment: {positive, neutral, negative}, top_aspects: [{aspect, score}], open_fraud_flags, churn_at_risk, latest_eval: EvalReport|null}`
- `GET /admin/ai/settings`, `PUT /admin/ai/settings {features: {assistant: true, ...}, daily_user_requests, daily_user_tokens, daily_budget_usd | monthly_budget_usd}` (monthly is converted to a daily budget ÷ 30). The `search` and `recommendations` switches control semantic matching and personalisation (no LLM); the others control LLM use.
- `POST /admin/ai/eval` → runs the offline evaluation suite → `EvalReport {id, ran_at, engine, passed, duration, suites: [{name, engine, cases, passed, skipped, metric, value, threshold, pass, status: "pass"|"fail"|"skipped", failures}]}`; `GET /admin/ai/eval` latest. A suite whose cases were all skipped reports `status: "skipped"`, never a pass with value 0.
- `GET /admin/audit-logs?action&entity_type&actor_id&page`
- `GET /admin/jobs?status=dead|failed|pending|running|done&page`, `POST /admin/jobs/{id}/retry`
- `GET /admin/system` → `{database: {...pool stats}, queue: {pending, running, dead}, outbox_lag_seconds, redis, version, uptime_seconds}`
- `GET /announcements` (public, active for role) ; admin `GET|POST /admin/announcements`, `PATCH|DELETE /admin/announcements/{id}`
