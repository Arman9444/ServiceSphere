# ServiceSphere database reference

This document describes the PostgreSQL schema exactly as the migrations in `migrations/` create it, and how the Go code in `internal/` uses it. Wherever this document and the code disagree, the code is right; please fix the document.

- Engine: PostgreSQL. The development compose file uses the `pgvector/pgvector` image. Plain PostgreSQL without pgvector also works (see [AI tables and optional pgvector](#11-ai-tables-and-optional-pgvector)).
- Driver: `github.com/jackc/pgx/v5` with `pgxpool` (`internal/platform/database/database.go`).
- Extensions created by migration 0001: `citext`, `pg_trgm`, `btree_gist`. Migration 0006 tries to create `vector` and does not fail if it is unavailable.
- Migrations: 7 files (`0001_identity` … `0007_review_public_indexes`). Together they create 46 application tables plus the runner's own `schema_migrations` table.

Contents

1. [Connection and transaction helpers](#1-connection-and-transaction-helpers)
2. [Migrations: how they are embedded and applied](#2-migrations-how-they-are-embedded-and-applied)
3. [Entity-relationship diagrams](#3-entity-relationship-diagrams)
4. [Table reference: identity](#4-table-reference-identity-0001)
5. [Table reference: catalog and availability](#5-table-reference-catalog-and-availability-0002)
6. [Table reference: bookings and payments](#6-table-reference-bookings-and-payments-0003)
7. [Table reference: reviews, support, disputes](#7-table-reference-reviews-support-disputes-0004)
8. [Table reference: platform](#8-table-reference-platform-0005)
9. [Table reference: AI](#9-table-reference-ai-0006)
10. [Double-booking prevention](#10-double-booking-prevention)
11. [AI tables and optional pgvector](#11-ai-tables-and-optional-pgvector)
12. [Money](#12-money)
13. [Idempotency keys](#13-idempotency-keys)
14. [Transactional outbox and job queue](#14-transactional-outbox-and-job-queue)
15. [Data retention](#15-data-retention)
16. [Known gaps and observations](#16-known-gaps-and-observations)

---

## 1. Connection and transaction helpers

File: `internal/platform/database/database.go`.

| Setting | Value |
|---|---|
| `MaxConnLifetime` | 1 h |
| `MaxConnIdleTime` | 15 min |
| `HealthCheckPeriod` | 30 s |
| Session `timezone` | `UTC` |
| `application_name` | `servicesphere` |
| Ping timeout on connect | 5 s |

- `WithTx(ctx, pool, fn)` runs `fn` in a transaction. It rolls back if `fn` returns an error or panics, and commits otherwise. Every multi-row business change (booking create, payment outcome, refund, account deletion, and so on) uses it.
- SQLSTATE helpers map Postgres errors to domain errors. The constants are:

  | SQLSTATE | Meaning |
  |---|---|
  | `23505` | unique violation |
  | `23503` | foreign-key violation |
  | `23514` | check violation |
  | `23P01` | exclusion violation |
  | `40001` | serialization failure |
  | `40P01` | deadlock |

  The helpers include `IsExclusionViolation`. The booking service uses it to turn an overlap into a 409.

## 2. Migrations: how they are embedded and applied

**Embedding.** `migrations/embed.go` contains `//go:embed *.sql` and exports `var FS embed.FS`. Every `.sql` file in `migrations/` is compiled into the binary, so a deployed binary needs no files on disk.

**Runner.** `internal/platform/database/migrate.go` works as follows:

- File names must match `^(\d{4})_([a-z0-9_]+)\.up\.sql$`. `LoadMigrations` sorts by version and rejects duplicate version numbers.
- `Migrate` takes a session-level `pg_advisory_lock(72_011_947_204)`. Two processes starting at once, such as the API and the worker, therefore cannot both apply migrations.
- It creates `schema_migrations (version, name, applied_at)` if missing, reads the applied versions, and applies each pending file.
- Each migration runs in **its own transaction together with its `schema_migrations` insert**. A failing migration leaves no partial state and is retried on the next start.
- There are **no down migrations**. Nothing stores a checksum, so editing a file that has already been applied has no effect on existing databases and is not detected.
- `MigrationStatus` lists each file and whether it has been applied.

**Who runs it.**

- `app.New` (`internal/app/app.go`) calls `Migrate` at startup. Starting the API or the worker brings the schema up to date.
- `go run ./cmd/migrate` applies migrations on their own.
- `go run ./cmd/migrate status` prints applied and pending migrations.
- `go run ./cmd/migrate createdb` creates the database named in `DATABASE_URL` if it is missing.

**Tests.** `internal/platform/database/migrate_test.go` has two tests:

- `TestLoadMigrationsOrdersAndRejectsDuplicates` checks file ordering and rejects duplicate versions.
- `TestMigrationsApplyAndAreIdempotent` applies all migrations, checks that a second run applies 0, and checks that at least 30 tables exist.

### How to add a migration

1. Create `migrations/0008_<short_name>.up.sql`. Use the next unused 4-digit number and only lowercase letters, digits and `_` in the name.
2. Write forward-only, idempotent-where-cheap SQL. Since the file runs inside a transaction, statements that cannot run in a transaction block (for example `CREATE INDEX CONCURRENTLY`, or `ALTER TYPE … ADD VALUE` used in the same transaction) will fail. Put such work in a separate operational step.
3. Never edit an applied migration. Add a new one instead, because the runner only checks the version number.
4. Run `go run ./cmd/migrate` (or start the API) and then `go run ./cmd/migrate status`.
5. If the table holds data that grows without bound, decide on retention and add it to `retentionJob` (section 15).
6. Run `go test ./internal/platform/database/...` with `TEST_DATABASE_URL` set. That runs `TestMigrationsApplyAndAreIdempotent`.

### Shared SQL functions (0001)

- `set_updated_at()` is a trigger function that sets `updated_at = now()`. `BEFORE UPDATE` triggers use it on 15 tables: `users`, `customer_profiles`, `provider_profiles`, `service_categories`, `services`, `bookings`, `payments`, `refunds`, `reviews`, `support_tickets`, `disputes`, `jobs`, `announcements`, `conversations` and `knowledge_documents`. Other tables that have an `updated_at` column (for example `ai_settings` and `embeddings`) set it explicitly in the code.
- `ss_text_array_to_string(text[])` is an `IMMUTABLE` wrapper used by the generated `services.search_tsv` column. The built-in `array_to_string` is not immutable, so it cannot appear in a generated column.

---

## 3. Entity-relationship diagrams

The diagrams show primary keys, foreign keys and the most important columns only. Full column lists are in sections 4–9. FK actions are noted in the relationship labels. "cascade" means `ON DELETE CASCADE`, "set null" means `ON DELETE SET NULL`, and no label means the default `NO ACTION`.

### 3.1 Identity, catalog and availability

```mermaid
erDiagram
    users ||--o| customer_profiles : "user_id (cascade)"
    users ||--o| provider_profiles : "user_id unique (cascade)"
    users ||--o{ auth_sessions : "cascade"
    auth_sessions ||--o{ refresh_tokens : "cascade"
    users ||--o{ user_tokens : "cascade"
    provider_profiles ||--o{ provider_verifications : "cascade"
    users |o--o{ provider_verifications : "reviewer_id"
    service_categories |o--o{ service_categories : "parent_id (restrict)"
    provider_profiles ||--o{ services : "cascade"
    service_categories ||--o{ services : "category_id"
    services ||--o{ service_images : "cascade"
    provider_profiles ||--o{ provider_availability : "cascade"
    provider_profiles ||--o{ availability_exceptions : "cascade"
    users ||--o{ favorite_providers : "cascade"
    provider_profiles ||--o{ favorite_providers : "cascade"
    users ||--o{ favorite_services : "cascade"
    services ||--o{ favorite_services : "cascade"

    users {
        uuid id PK
        citext email UK
        text password_hash
        text role "customer|provider|admin"
        text status "active|suspended|deleted"
        int failed_login_count
        timestamptz locked_until
        timestamptz deleted_at
    }
    provider_profiles {
        uuid id PK
        uuid user_id FK
        text slug UK
        text verification_status
        numeric rating_avg
        int min_notice_minutes
        int booking_horizon_days
        int slot_interval_minutes
    }
    services {
        uuid id PK
        uuid provider_id FK
        uuid category_id FK
        text slug UK
        bigint price_cents
        int duration_minutes
        text status
        tsvector search_tsv "generated"
        timestamptz deleted_at
    }
    auth_sessions {
        uuid id PK
        uuid user_id FK
        timestamptz expires_at
        timestamptz revoked_at
    }
    refresh_tokens {
        uuid id PK
        uuid session_id FK
        bytea token_hash UK
        timestamptz used_at
    }
```

### 3.2 Bookings, payments, reviews, support and disputes

```mermaid
erDiagram
    users ||--o{ bookings : "customer_id"
    provider_profiles ||--o{ bookings : "provider_id"
    services ||--o{ bookings : "service_id"
    bookings ||--o{ booking_status_history : "cascade"
    bookings ||--o{ payments : "booking_id"
    payments ||--o{ refunds : "payment_id"
    bookings ||--o{ refunds : "booking_id"
    bookings ||--o| reviews : "booking_id unique"
    reviews ||--o{ review_reports : "cascade"
    reviews ||--o| review_analyses : "review_id PK (cascade)"
    users ||--o{ support_tickets : "requester_id"
    bookings |o--o{ support_tickets : "booking_id"
    support_tickets |o--o{ support_tickets : "duplicate_of"
    support_tickets ||--o{ ticket_messages : "cascade"
    bookings ||--o{ disputes : "booking_id"
    support_tickets |o--o{ disputes : "ticket_id"
    refunds |o--o| disputes : "refund_id"
    users ||--o{ idempotency_keys : "cascade"

    bookings {
        uuid id PK
        text reference UK
        uuid customer_id FK
        uuid provider_id FK
        uuid service_id FK
        timestamptz starts_at
        timestamptz ends_at
        text status
        bigint price_cents
        bigint platform_fee_cents
    }
    payments {
        uuid id PK
        uuid booking_id FK
        bigint amount_cents
        bigint refunded_cents
        text status
        text gateway
        text gateway_session_id
    }
    refunds {
        uuid id PK
        uuid payment_id FK
        uuid booking_id FK
        bigint amount_cents
        text status
        text policy
    }
    reviews {
        uuid id PK
        uuid booking_id FK
        int rating
        text status "published|hidden|flagged"
    }
    disputes {
        uuid id PK
        uuid booking_id FK
        text reason
        text status
        uuid refund_id FK
    }
    webhook_events {
        uuid id PK
        text gateway
        text event_id
        timestamptz processed_at
        text error
    }
    sandbox_checkout_sessions {
        text id PK
        bigint amount_cents
        text status
    }
```

`webhook_events` and `sandbox_checkout_sessions` have no foreign keys. The link from a payment to a gateway session is the text column `payments.gateway_session_id`.

### 3.3 Platform and AI

```mermaid
erDiagram
    users ||--o{ notifications : "cascade"
    users |o--o{ audit_logs : "actor_id (set null)"
    users |o--o{ search_history : "cascade"
    users |o--o{ recommendation_events : "cascade"
    services ||--o{ recommendation_events : "cascade"
    users |o--o{ ai_usage_logs : "set null"
    users ||--o{ conversations : "cascade"
    conversations ||--o{ conversation_messages : "cascade"
    users ||--o{ ai_pending_actions : "cascade"
    conversations |o--o{ ai_pending_actions : "cascade"
    conversations |o--o{ ai_tool_calls : "set null"
    users |o--o{ ai_tool_calls : "set null"
    knowledge_documents ||--o{ document_chunks : "cascade"

    outbox_events {
        bigint id PK
        text event_type
        jsonb payload
        timestamptz dispatched_at
    }
    jobs {
        uuid id PK
        text kind
        text status "queued|running|done|dead"
        int attempts
        timestamptz run_at
        text dedupe_key UK
    }
    embeddings {
        text entity_type PK "service|chunk|ticket"
        uuid entity_id PK
        text model
        bytea content_hash
        vector_or_real_array embedding "vector(768) or real[768]"
    }
    knowledge_documents {
        uuid id PK
        text source UK
        text visibility
        text status
    }
    document_chunks {
        uuid id PK
        uuid document_id FK
        int chunk_index
        text visibility
        tsvector tsv "generated"
    }
    ai_pending_actions {
        uuid id PK
        uuid user_id FK
        text action "create_booking|cancel_booking"
        jsonb args
        text status
        timestamptz expires_at
    }
```

`embeddings` is polymorphic: `entity_id` points to `services.id`, `document_chunks.id` or `support_tickets.id`, depending on `entity_type`, and has **no foreign key**. Removing an entity does not remove its vector. Tables with no relations at all: `email_messages`, `announcements` (only `created_by → users`), `fraud_flags` (polymorphic `subject_type`/`subject_id`, no FK), `ml_models` and `ai_settings`.

---

## 4. Table reference: identity (0001)

### `users`
Every account: customers, providers and admins.

- Key columns:
  - `email citext UNIQUE` (case-insensitive);
  - `password_hash` (Argon2id; see `internal/auth/password.go`);
  - `role` CHECK in `customer`, `provider`, `admin`;
  - `status` CHECK in `active`, `suspended`, `deleted`;
  - `full_name` CHECK length 1–120;
  - `email_verified_at`, `last_login_at`, `failed_login_count`, `locked_until`, `deleted_at`.
- Lockout: `internal/auth/service.go` constructs the service with `MaxFailedLogins: 10, LockDuration: 15 * time.Minute`. The repository increments `failed_login_count` and sets `locked_until`.
- Account deletion is a soft delete with anonymisation (`internal/user/user.go` `Delete`). It is refused while the user has active bookings. Then:
  - email becomes `deleted+<id>@deleted.invalid`;
  - name becomes "Deleted user";
  - phone and avatar are cleared;
  - password hash becomes `'!'`;
  - the customer address and city are cleared;
  - the provider's services are paused;
  - favourites, search history, conversations (and through the cascade, their messages and pending actions) and notifications are deleted;
  - all sessions are revoked.
- Indexes:

  | Index | Definition | Used by |
  |---|---|---|
  | `users_role_status_idx` | `(role, status)` | Admin user list filters `u.role = $2` / `u.status = $3` (`internal/user/user.go` `AdminList`). The filters are written as `($2 = '' OR u.role = $2)`, so the index helps only when a filter is set and the plan is custom. |
  | `users_created_at_idx` | `(created_at)` | Admin user list `ORDER BY u.created_at DESC, u.id` (`internal/user/user.go`). The admin signup chart joins on `(u.created_at AT TIME ZONE 'Asia/Dhaka')::date`, an expression this index cannot serve. |
  | `users_name_trgm_idx` | GIN `full_name gin_trgm_ops` | `ILIKE '%…%'` on `u.full_name` in admin user search, the admin booking list (`internal/booking/service.go`) and the admin ticket queue (`internal/support/support.go`). These predicates are inside `OR` chains with other columns, so whether the planner uses the index depends on the query. |

### `customer_profiles`
- One row per customer. `user_id` is the PK and an FK to `users` with cascade.
- Columns `city`, `address`, and `preferred_language` CHECK in `en`, `bn`.

### `provider_profiles`
Provider business profile and scheduling settings.

- `user_id UNIQUE` FK cascade; `slug UNIQUE`; `business_name`, `bio`, `city`, `service_areas text[]`.
- `years_experience` CHECK 0–80; `timezone` default `Asia/Dhaka`.
- `verification_status` CHECK in `unsubmitted`, `pending`, `approved`, `rejected`.
- `rating_avg numeric(3,2)`, `rating_count`, `completed_bookings`.
- Scheduling:
  - `min_notice_minutes` CHECK 0–10080, default 120;
  - `booking_horizon_days` CHECK 1–365, default 60;
  - `slot_interval_minutes` CHECK IN (15, 30, 60), default 30.
- The booking service locks this row with `SELECT … FOR UPDATE` (section 10).
- Indexes:

  | Index | Definition | Used by |
  |---|---|---|
  | `provider_profiles_status_city_idx` | `(verification_status, lower(city))` | Public provider list `WHERE p.verification_status = 'approved' … lower(p.city) = lower($2)` (`internal/provider/provider.go` `List`). The admin verification queue uses `WHERE p.verification_status = $1`. |
  | `provider_profiles_name_trgm_idx` | GIN `business_name gin_trgm_ops` | `similarity(business_name, $1) > 0.3` / `ILIKE` in search suggestions (`internal/search/search.go`), the public provider list, and the admin service list (`internal/catalog/catalog.go`) |

### `provider_verifications`
Identity and trade documents a provider uploads for admin review.

- Columns:
  - `document_type` CHECK in `national_id`, `trade_license`, `certificate`, `other`;
  - `file_key`, `file_name`, `content_type`;
  - `size_bytes` CHECK > 0;
  - `status` CHECK in `pending`, `approved`, `rejected`;
  - `reviewer_id → users`, `review_note`, `reviewed_at`.
- Files live in the **private** storage area and are streamed only to an admin or the owning provider (`internal/provider/provider.go` `OpenDocument`).
- Indexes:
  - `provider_verifications_provider_idx (provider_id, created_at DESC)` serves `WHERE provider_id = $1 ORDER BY created_at DESC`;
  - partial `provider_verifications_pending_idx (created_at) WHERE status = 'pending'` matches the admin dashboard's `count(*) … WHERE status = 'pending'` (`internal/analytics/service.go`).

### `auth_sessions`, `refresh_tokens`, `user_tokens`
- `auth_sessions` has one row per login:
  - columns `user_agent`, `ip`, `last_seen_at`, `expires_at`, `revoked_at`, `revoked_reason`;
  - partial index `auth_sessions_user_idx (user_id) WHERE revoked_at IS NULL` serves the session list and "revoke all sessions".
- `refresh_tokens` stores the SHA-256 hash only (`token_hash bytea UNIQUE`):
  - `used_at` marks a rotated token;
  - presenting a token that already has `used_at` revokes the whole session (`internal/auth/service.go` `Refresh`, audit action `auth.refresh_reuse_detected`);
  - index `refresh_tokens_session_idx (session_id)`.
- `user_tokens` holds email-verification and password-reset tokens:
  - `purpose` CHECK in `email_verification`, `password_reset`;
  - `token_hash UNIQUE`, `expires_at`, `used_at`;
  - index `user_tokens_user_purpose_idx (user_id, purpose)`.

---

## 5. Table reference: catalog and availability (0002)

### `service_categories`
- A hierarchical taxonomy: `parent_id → service_categories` with `ON DELETE RESTRICT`.
- Constraints:
  - `slug UNIQUE` with a regex CHECK;
  - `name` CHECK 2–80.
- Other columns: `name_bn` (Bangla name), `keywords text[]`, `icon`, `sort_order`, `is_active`.
- Index `service_categories_parent_idx (parent_id)`.
- Search suggestions match `name`, `name_bn` and `unnest(keywords)` with `ILIKE`.

### `services`
A provider's bookable listing.

- Constraints:
  - `title` CHECK 3–140; `slug UNIQUE`; `description` ≤ 5000;
  - `price_cents bigint` CHECK ≥ 0;
  - `price_type` CHECK in `fixed`, `starting_at`, `hourly`;
  - `currency char(3)` default `BDT`;
  - `duration_minutes` CHECK 15–720;
  - `location_type` CHECK in `on_site`, `in_store`, `remote`;
  - `status` CHECK in `draft`, `active`, `paused`, `suspended`.
- Other columns: `city`, `tags text[]`, `moderation_note`, `seo_title`, `seo_description`, `rating_avg`, `rating_count`, `booking_count`, and `deleted_at` (soft delete).
- `search_tsv` is a generated column: weight A for the title, B for the tags (through `ss_text_array_to_string`), C for the description.
- Indexes:

  | Index | Definition | Used by |
  |---|---|---|
  | `services_search_tsv_idx` | GIN `(search_tsv)` | Keyword retrieval in `internal/search/search.go`: `ts_rank_cd(...)` plus a `search_tsv @@ query` condition |
  | `services_title_trgm_idx` | GIN `title gin_trgm_ops` | `similarity(s.title, q) > 0.25` in keyword search; `similarity(s.title,$1) > 0.3` / prefix `ILIKE` in `/search/suggest`; admin service search `ILIKE` |
  | `services_live_category_idx` | `(category_id, price_cents) WHERE status='active' AND deleted_at IS NULL` | Public listing filters by category and price range on live services (search filters) |
  | `services_provider_idx` | `(provider_id) WHERE deleted_at IS NULL` | A provider's own service list; the provider-scoped `EXISTS` sub-queries in the provider list |
  | `services_city_idx` | `(lower(city)) WHERE status='active' AND deleted_at IS NULL` | The `lower(s.city) = lower(?)` filter in search and popularity recommendations (`internal/recommendation/recommendation.go`). In search the predicate is `(lower(s.city) = lower(?) OR s.location_type = 'remote')`, which limits index use. |

### `service_images`
- `service_id` FK cascade; columns `file_key`, `url`, `alt_text`, `sort_order`.
- Index `(service_id, sort_order)`.
- Files are stored in the **public** storage area (served at `/uploads/*`).

### `provider_availability` and `availability_exceptions`
- `provider_availability` holds weekly working hours:
  - `weekday` CHECK 0–6; `start_time`, `end_time`; CHECK `end_time > start_time`;
  - index `(provider_id, weekday)`.
- `availability_exceptions` holds one row per provider per date: `UNIQUE (provider_id, date)`.
  - `kind` CHECK in `unavailable`, `custom_hours`.
  - A consistency CHECK ties `start_time`/`end_time` to `kind`.
- Both feed `booking.LoadSchedule`, which computes slots.

### `favorite_providers`, `favorite_services`
- Join tables with composite primary keys; all FKs cascade.
- `favorite_services_service_idx (service_id)` serves reverse lookups.

---

## 6. Table reference: bookings and payments (0003)

### `bookings`
- Identity and parties:
  - `reference UNIQUE` (human-readable reference, used by the assistant's `findBooking`);
  - `customer_id → users`, `provider_id → provider_profiles`, `service_id → services`, all without cascade, so bookings survive catalog changes.
- Snapshots:
  - `service_title`;
  - `price_cents` CHECK ≥ 0;
  - `platform_fee_cents` CHECK ≥ 0;
  - `currency`.
- Details:
  - `customer_notes` ≤ 1000, `address` ≤ 300;
  - `source` CHECK in `web`, `assistant`.
- `status` CHECK in `pending`, `accepted`, `rejected`, `confirmed`, `in_progress`, `completed`, `cancelled`, `disputed`, `expired`.
- Timestamps:
  - `starts_at`, `ends_at`, with CHECK `ends_at > starts_at`;
  - `cancellation_reason`, `cancelled_by → users`;
  - lifecycle timestamps `accepted_at`, `confirmed_at`, `started_at`, `completed_at`, `cancelled_at`.
- Exclusion constraint `bookings_no_overlap` (section 10). Postgres backs it with its own GiST index.
- Indexes:

  | Index | Definition | Used by |
  |---|---|---|
  | `bookings_customer_idx` | `(customer_id, starts_at DESC)` | Customer booking list (`List` scope `b.customer_id = $x`), the assistant's `get_customer_bookings` tool, and fraud and analytics per-customer aggregates |
  | `bookings_provider_idx` | `(provider_id, starts_at)` | `LoadSchedule`'s busy-interval query (provider plus status in the four slot-holding statuses plus a time window), the provider booking list, and provider analytics |
  | `bookings_service_idx` | `(service_id)` | Per-service counts (recommendation co-booking and popularity) and FK lookups |
  | `bookings_status_starts_idx` | `(status, starts_at)` | `ExpireStale` (`status = 'pending'`/`'accepted'` with time bounds) and the admin status filters |
  | `bookings_created_idx` | `(created_at)` | Recent-window predicates `b.created_at > now() - interval '30 days'` / `'90 days'` in analytics, the fraud scan and popularity recommendations |

### `booking_status_history`
- An append-only audit of every transition: `from_status`, `to_status`, `actor_id`, `actor_role`, `reason`.
- Identity PK; index `(booking_id, id)`.
- Written in the same transaction as the transition (`internal/booking/service.go`).
- `TestLifecycleAndAuthorization` asserts 5 history rows for a full lifecycle.

### `payments`
- Columns:
  - `amount_cents` CHECK > 0, `currency`;
  - `status` CHECK in `pending`, `succeeded`, `failed`, `cancelled`, `refunded`, `partially_refunded`;
  - `gateway`, `gateway_session_id`, `gateway_payment_id`, `checkout_url`;
  - `refunded_cents` with CHECK `0 ≤ refunded_cents ≤ amount_cents`;
  - `failure_reason`, `paid_at`.
- `UNIQUE (gateway, gateway_session_id)`.
- The partial unique index `payments_one_live_per_booking (booking_id) WHERE status IN ('pending','succeeded','refunded','partially_refunded')` allows at most one live payment per booking. After a `failed` or `cancelled` payment a new one can be created.
- `applyOutcome` (`internal/payment/service.go`) locks the payment row `FOR UPDATE` by `(gateway, gateway_session_id)` and applies an outcome only while `status = 'pending'`. Duplicate webhooks and the reconciliation job are therefore idempotent.
- Indexes:
  - `payments_customer_idx (customer_id, created_at DESC)` for the customer's payment list;
  - `payments_status_idx (status, created_at)` for the admin lists and the reconciliation job (pending payments).

### `refunds`
- Columns:
  - `amount_cents`;
  - `status` CHECK in `requested`, `approved`, `processing`, `succeeded`, `rejected`, `failed`;
  - `reason`;
  - `policy` (default `'manual'`; the code also writes `late_payment_auto_refund` and `dispute_resolution`);
  - `requested_by`, `decided_by`, `decision_note`, `decided_at`, `gateway_refund_id`, `failure_reason`.
- `createRefund` rejects a refund larger than `paid − refunded − pending refunds` (`refund_exceeds_payment`).
- Indexes `refunds_status_idx (status, created_at)` (admin queue) and `refunds_payment_idx (payment_id)` (the pending-sum query above).

### `webhook_events`
- `UNIQUE (gateway, event_id)`; columns `event_type`, `payload`, `received_at`, `processed_at`, `error`.
- `HandleWebhook` runs `INSERT … ON CONFLICT (gateway, event_id) DO NOTHING`. A redelivered event whose `processed_at` is already set is acknowledged without reprocessing.
- A correctly signed event that references a session this deployment never created is marked processed, with `error` set, and the API answers 200 (`TestPaymentWebhookSignatures`).

### `sandbox_checkout_sessions`
- State of the in-repo simulated payment provider (`internal/payment/gateway.go` `Sandbox`).
- Text PK; `status` CHECK in `open`, `paid`, `failed`, `expired`; `amount_cents`, `refunded_cents`.

### `idempotency_keys`
See section 13.

---

## 7. Table reference: reviews, support, disputes (0004)

### `reviews`
- Columns:
  - `booking_id UNIQUE` (one review per booking);
  - `customer_id`, `provider_id`, `service_id`;
  - `rating` CHECK 1–5; `comment` ≤ 2000;
  - `status` CHECK in `published`, `hidden`, `flagged`;
  - `provider_response` ≤ 1000, `responded_at`, `moderation_note`.
- Indexes:

  | Index | Definition | Used by |
  |---|---|---|
  | `reviews_provider_idx` | `(provider_id, created_at DESC) WHERE status IN ('published','flagged')` | Public provider review lists. Migration 0007 recreated it with the same predicate as the public queries (`publicStatus` in `internal/review/review.go`), so the planner can use it. |
  | `reviews_service_idx` | `(service_id) WHERE status IN ('published','flagged')` | Per-service lists and aggregates (also 0007) |
  | `reviews_customer_idx` | `(customer_id)` | `GET /me/reviews`; fraud and analytics per-customer counts |
  | `reviews_status_idx` | `(status, created_at)` | Admin moderation list `WHERE ($1 = '' OR r.status = $1)` |

### `review_reports`
- `reason` CHECK 3–500; `status` CHECK in `open`, `resolved`.
- `UNIQUE (review_id, reporter_id)` gives one report per user per review.
- Three open reports set a review to `flagged`.

### `review_analyses`
- AI output for a review, one row per review: PK `review_id` FK cascade.
- Columns:
  - `sentiment` (enum CHECK), `score real`;
  - `aspects jsonb`, `topics text[]`, `is_complaint`, `summary`;
  - `engine`, `model`, `analyzed_at`.
- Written by the review analysis job (`internal/review`, `internal/ai/reviewai`).

### `support_tickets`
- Columns:
  - `reference UNIQUE`; `subject` CHECK 3–200;
  - `status` CHECK in `open`, `pending`, `resolved`, `closed`;
  - `category` CHECK in `booking`, `payment`, `refund`, `account`, `technical`, `provider_conduct`, `safety`, `other`;
  - `urgency` CHECK in `low`, `medium`, `high`, `critical`;
  - `department` CHECK in `general`, `billing`, `operations`, `trust_safety`, `technical`;
  - `assignee_id`, `ai_summary`, `ai_engine`, `duplicate_of → support_tickets`, `last_message_at`.
- Indexes:
  - `support_tickets_requester_idx (requester_id, created_at DESC)` for the requester's ticket list and the duplicate-candidate query;
  - `support_tickets_queue_idx (status, urgency, last_message_at DESC)` for the admin queue.

### `ticket_messages`
- `body` CHECK 1–5000; `is_internal` (admin-only notes); `author_role`.
- Index `(ticket_id, created_at)`.

### `disputes`
- Columns:
  - `reason` CHECK in `no_show`, `poor_quality`, `incomplete_work`, `overcharged`, `damage`, `other`;
  - `details` CHECK 10–3000;
  - `status` CHECK in `open`, `under_review`, `resolved_refund`, `resolved_no_refund`;
  - `ticket_id`, `refund_id → refunds`, `resolution_note`, `decided_by`, `decided_at`.
- The partial unique index `disputes_one_open_per_booking (booking_id) WHERE status IN ('open','under_review')` allows only one active dispute per booking.
- `disputes_status_idx (status, created_at)` serves the admin queue.

---

## 8. Table reference: platform (0005)

| Table | Purpose and constraints | Indexes and their queries |
|---|---|---|
| `notifications` | In-app notifications. `UNIQUE (user_id, dedupe_key)` makes at-least-once event handlers idempotent. | `notifications_user_idx (user_id, created_at DESC)`: the list query `WHERE user_id = $1 … ORDER BY created_at DESC` (`internal/notification/notification.go`). Partial `notifications_unread_idx (user_id) WHERE read_at IS NULL`: the unread count and "mark all read" (`UPDATE … WHERE user_id = $1 AND read_at IS NULL`). |
| `email_messages` | Outgoing email log. `status` CHECK in `queued`, `sent`, `failed`; `dedupe_key UNIQUE`. | `email_messages_created_idx (created_at)`: the retention delete |
| `outbox_events` | Transactional outbox (section 14). Identity PK. | Partial `outbox_events_pending_idx (id) WHERE dispatched_at IS NULL`: the dispatcher's claim query |
| `jobs` | Postgres job queue (section 14). `status` CHECK in `queued`, `running`, `done`, `dead`; `max_attempts` default 5; `dedupe_key UNIQUE`. | `jobs_ready_idx (run_at) WHERE status='queued'`: the claim query. `jobs_running_idx (locked_at) WHERE status='running'`: the reaper. `jobs_status_kind_idx (status, kind)`: the admin job list and the status summary (`internal/ops/ops.go`). |
| `audit_logs` | Append-only audit trail. `actor_id → users ON DELETE SET NULL`; `actor_role`, `action`, `entity_type`, `entity_id`, `metadata jsonb`, `ip`, `request_id`. The application never updates or deletes audit rows (no `UPDATE`/`DELETE` on `audit_logs` in Go code). | `audit_logs_created_idx (created_at DESC)`: the admin list. `audit_logs_entity_idx (entity_type, entity_id)` and `audit_logs_actor_idx (actor_id, created_at DESC)`: the filters in `internal/audit/audit.go`. |
| `announcements` | Admin banners. `audience` CHECK in `all`, `customer`, `provider`; `is_active`, `starts_at`, `ends_at`. | none |
| `search_history` | Logged-in users' searches (page 1 only). `user_id` FK cascade, nullable; `query`, `filters`, `mode`, `results_count`. | `search_history_user_idx (user_id, created_at DESC)`: `GET /me/search-history` and recommendation seeding (`… WHERE user_id = $1 ORDER BY created_at DESC LIMIT 3`). `search_history_created_idx`: retention. |
| `recommendation_events` | Impression and click telemetry. `event` CHECK in `impression`, `click`, `book`; `strategy`, `position`. | `(user_id, created_at DESC)` and `(service_id, event)` |
| `fraud_flags` | Explainable risk flags for human review. `subject_type` CHECK in `user`, `provider`, `review`, `payment`; `severity` low/medium/high; `score real`; `details jsonb`; `status` open/dismissed/confirmed. | Partial unique `fraud_flags_one_open (subject_type, subject_id, rule) WHERE status='open'`: one open flag per subject and rule, used by the scanner's upsert. `fraud_flags_status_idx (status, severity, created_at DESC)`: the admin list. |
| `ml_models` | Trained model parameters and metrics (the cancellation-risk logistic regression). `UNIQUE (name, version)`; `params`, `metrics jsonb`; `sample_count`, `trained_at`. | none |

---

## 9. Table reference: AI (0006)

| Table | Purpose and constraints | Indexes |
|---|---|---|
| `ai_settings` | Key/value JSON settings. The router reads keys `features` and `limits`. `RunEval` stores `eval_latest`. `updated_by → users`. | PK `key` |
| `ai_usage_logs` | One row per LLM attempt and per logged baseline call. Columns: `feature`; `engine` CHECK `llm`/`baseline`; `provider`, `model`; `input_tokens`, `output_tokens`; `cost_micros` (estimated USD × 10⁶); `latency_ms`; `status` CHECK in `ok`, `error`, `fallback`, `quota_exceeded`, `cached`; `error_code`. **No prompt or response text.** | `ai_usage_logs_user_idx (user_id, created_at DESC)`: the per-user daily quota count in `internal/ai/llm/router.go`. `ai_usage_logs_created_idx (created_at)`: the global spend sum `WHERE created_at >= date_trunc('day', now())`, the ops overview and retention. |
| `conversations` | Assistant conversations. `user_id` FK cascade; `title`, `language`, `state jsonb`. | `(user_id, updated_at DESC)` |
| `conversation_messages` | Full message text (`content`) plus `payload jsonb` (cards, actions) and `engine`. `role` CHECK in `user`, `assistant`, `tool`. | `(conversation_id, created_at)` |
| `ai_pending_actions` | Booking or cancellation proposals awaiting the user's confirmation. `action` CHECK in `create_booking`, `cancel_booking`; `args jsonb`, `summary`; `status` CHECK in `pending`, `confirmed`, `cancelled`, `expired`, `failed`; `result`, `expires_at`, `decided_at`. | `(user_id, status)` |
| `ai_tool_calls` | Audit of every tool invocation by the agent or the baseline. Columns: `tool`, `args`, `error`, `duration_ms`; `status` CHECK in `ok`, `invalid_args`, `forbidden`, `error`, `timeout`. `conversation_id` and `user_id` are `ON DELETE SET NULL`. | `ai_tool_calls_created_idx (created_at DESC)` |
| `knowledge_documents` | Knowledge-base documents. `title` CHECK 3–200; `source UNIQUE` (`builtin:…` for embedded docs, `admin:<uuid>` for admin-created docs); `visibility` CHECK in `public`, `customer`, `provider`, `admin`; `content_hash`; `status` in `pending`, `indexed`, `failed`; `chunk_count`, `error`. | `UNIQUE (source)` |
| `document_chunks` | Retrieval units. `UNIQUE (document_id, chunk_index)`; `heading`, `content`, `token_count`; `visibility` copied from the document; generated `tsv` (heading weight A, content weight B). | `document_chunks_tsv_idx` GIN: full-text retrieval in `internal/ai/rag/rag.go`. `document_chunks_visibility_idx`: the `c.visibility = ANY($roles)` filter. |
| `embeddings` | One vector per `(entity_type, entity_id)`. `entity_type` CHECK in `service`, `chunk`, `ticket`; `model`; `content_hash`; `embedding` (see section 11). | Partial HNSW indexes, created only when pgvector is available |

---

## 10. Double-booking prevention

Three independent layers stop two active bookings from overlapping for the same provider.

**Layer 1: application-level serialisation** (`internal/booking/service.go`, `Create`). Everything below runs inside one `database.WithTx` transaction:

1. `loadServiceInfo` loads the service. It must be bookable: the service is `active` and not deleted, the provider is `approved`, and the provider's user is `active`. Booking your own service is rejected. The price is read from the database at this point; the client never supplies it.
2. `SELECT 1 FROM provider_profiles WHERE id = $1 FOR UPDATE` takes a row lock on the provider. Concurrent booking attempts for the **same provider** queue behind this lock. Different providers do not contend.
3. `LoadSchedule` and `sched.Bookable(...)` recompute the provider's free slots from working hours, exceptions, notice period, horizon, slot grid and current busy bookings, and check that the requested start is a valid free slot.
4. The fee is computed as `price * feeBps / 10000` (integer arithmetic). `PLATFORM_FEE_BPS` defaults to 1000 (10 %) and is validated to 0–5000.
5. The booking is inserted with status `pending`, followed by the status-history row, the outbox event (`events.Publish`) and the audit row, all in the same transaction.

`Reschedule` uses the same provider lock and the same constraint mapping.

**Layer 2: the database constraint** (`migrations/0003_bookings_payments.up.sql`):

```sql
CONSTRAINT bookings_no_overlap EXCLUDE USING gist (
    provider_id WITH =,
    tstzrange(starts_at, ends_at, '[)') WITH &&
) WHERE (status IN ('pending', 'accepted', 'confirmed', 'in_progress'))
```

- `btree_gist` (0001) makes the `uuid =` comparison usable in a GiST exclusion.
- The range is half-open `[)`, so back-to-back bookings (one ends at 10:00, the next starts at 10:00) do not conflict.
- Only slot-holding statuses participate. `cancelled`, `rejected`, `expired`, `completed` and `disputed` bookings do not block the slot. `HoldsSlot` in `internal/booking/statemachine.go` mirrors this WHERE clause, and `LoadSchedule` uses the same four statuses for busy intervals.

The constraint holds even for writers that bypass the service (manual SQL, a future code path that forgets the lock).

**Layer 3: error mapping.** If the insert or update violates the constraint (SQLSTATE `23P01`), `database.IsExclusionViolation(err)` maps it to:

```go
errSlotTaken = apperr.Conflict("slot_unavailable", ...)
```

`internal/platform/httpx/httpx.go` maps `KindConflict` to **HTTP 409** with error code `slot_unavailable`. The assistant's booking proposal returns the same 409 code when the chosen slot has vanished (`errSlotGone` in `internal/ai/assistant/tools.go`).

**Tests** (`internal/booking/booking_integration_test.go`, which needs `TEST_DATABASE_URL`):

- `TestConcurrentBookingsForSameSlot` starts N = 20 goroutines released by a shared gate, all booking the same slot. It asserts exactly 1 success and 19 errors of kind `KindConflict`, and exactly 1 `pending` booking in the database.
- `TestExclusionConstraintIsFinalGuard` inserts an overlapping booking with raw SQL (bypassing the service) and expects SQLSTATE `23P01`. It also checks that adjacent bookings are accepted and that a cancelled booking does not block the slot.
- `TestSlotsReflectBookingsAndRescheduleCancel` checks that booked slots disappear from availability and reappear after cancellation, and that rescheduling moves them.
- `internal/server/server_test.go` `TestAssistantConfirmRevalidatesTheSlot` makes the slot unavailable between the assistant's proposal and the user's confirmation, and expects 409 `slot_unavailable` with the action marked `failed`.

## 11. AI tables and optional pgvector

Migration 0006 creates `embeddings` inside a `DO` block:

- It tries `CREATE EXTENSION IF NOT EXISTS vector`. A failure is caught and reported with `RAISE NOTICE`, so the migration still succeeds.
- **With pgvector:**
  - `embedding vector(768)`;
  - three partial HNSW indexes with `vector_cosine_ops`: `embeddings_service_hnsw` (`WHERE entity_type = 'service'`), `embeddings_chunk_hnsw` (`'chunk'`) and `embeddings_ticket_hnsw` (`'ticket'`).
- **Without pgvector:** `embedding real[]` with `CHECK (array_length(embedding, 1) = 768)` and no vector index.

The column type is fixed when 0006 runs. Installing pgvector later does **not** convert the column; that would need a new migration.

Runtime detection (`internal/ai/embedding/embedding.go`, `NewStore`) reads the column type from `pg_attribute` at startup:

- **pgvector mode** runs nearest-neighbour SQL with the cosine-distance operator `<=>`, always filtered by `model = $3`. Vectors produced by different embedding models are never compared.
- **`real[]` mode** keeps an in-memory index per entity type, refreshed every 5 minutes or invalidated on a local write, and scores cosine similarity in Go. This is O(n) per query and is meant for development. The cache is **per process**: vectors written by the worker process can take up to 5 minutes to appear in the API process's results.

All embedders emit 768-dimensional, L2-normalised vectors:

- the local `local:hash-concepts-v1`;
- `gemini:<model>`;
- `openai:<model>`.

`Upsert` skips an item when `sha256(model + text)` matches the stored `content_hash`. It embeds in batches of 50 and truncates text to 6000 characters.

The dev API at the time of writing reports `"pgvector": false` and `"embeddings": "local:hash-concepts-v1"` on `GET /api/v1/meta`. In this environment, therefore, the `real[]` fallback and the hashing embedder are what actually run.

**Who writes vectors.**

| Entity | Written by | When |
|---|---|---|
| Services | `embedding.service` / `embedding.backfill` jobs (`internal/search`) | Background jobs, plus an hourly backfill task |
| Knowledge chunks | Ingestion and reindex (`internal/ai/rag`) | Admin reindex runs in a goroutine |
| Tickets | `CreateTicket` in `internal/support/support.go`, for duplicate detection | Synchronously, right after the ticket insert; failures are only logged |

**Who reads them.** Hybrid search, recommendations (content similarity), RAG retrieval, and ticket duplicate and similar-ticket detection.

## 12. Money

- Every amount is an integer number of **poisha** (1 taka = 100 poisha) stored in `bigint` columns with a `_cents` suffix: `services.price_cents`, `bookings.price_cents`, `bookings.platform_fee_cents`, `payments.amount_cents`, `payments.refunded_cents`, `refunds.amount_cents` and `sandbox_checkout_sessions.amount_cents`. The suffix is historical; the unit is the minor unit of `currency`, which defaults to `BDT`.
- CHECK constraints keep amounts non-negative (payments strictly positive) and keep `refunded_cents` within `[0, amount_cents]`.
- No floating point is used for money:
  - the fee is `price * feeBps / 10000`;
  - refunds are `booking.RefundAmount(paidCents, percent) = paidCents * percent / 100`, integer division truncating towards zero.
- `ai_usage_logs.cost_micros` is a different unit: estimated USD × 1,000,000, used only for the AI budget.
- Some AI tool and description inputs use whole taka for humans (`max_price_taka` in the assistant's `search_services`, `price_taka` in the description generator facts). These are converted at the boundary.

## 13. Idempotency keys

Implementation: `internal/platform/idempotency/idempotency.go`. It is applied only to `POST /api/v1/bookings` and `POST /api/v1/bookings/{id}/payments` (`internal/server/router.go`).

- The client sends an `Idempotency-Key` header of 8–128 characters (the table CHECK enforces the same range).
- `request_hash = sha256(method + path + body)`.
- The middleware runs `INSERT INTO idempotency_keys … ON CONFLICT DO NOTHING` with PK `(user_id, key)`, so keys are scoped per user. Then:

  | Situation | Response |
  |---|---|
  | Row exists with a different hash | **422** `idempotency_key_reused` |
  | Row exists, not completed | **409** `request_in_progress` |
  | Row exists, completed | Stored `status_code` and `response_body` replayed, with header `Idempotent-Replayed: true` |

- 5xx responses delete the row so the client can retry.
- `idempotency_keys_created_idx (created_at)` serves the retention delete (rows older than 2 days).

## 14. Transactional outbox and job queue

**Outbox** (`internal/events/events.go`):

- `events.Publish(ctx, tx, Event)` inserts into `outbox_events` **inside the caller's transaction**. The event exists if and only if the business change committed.
- The dispatcher runs:

  ```sql
  SELECT … FROM outbox_events WHERE dispatched_at IS NULL ORDER BY id FOR UPDATE SKIP LOCKED LIMIT $1
  ```

  with a batch of 100. For each event it enqueues one job per subscribed handler with dedupe key `evt:<event id>:<job kind>`, then sets `dispatched_at`.
- Polling backs off from 300 ms to 3 s when idle.
- `SKIP LOCKED` lets several dispatcher instances run without blocking each other or double-dispatching.
- Delivery is at-least-once, so handlers must be idempotent. Notifications use `UNIQUE (user_id, dedupe_key)` and jobs use `UNIQUE dedupe_key`.

**Jobs** (`internal/jobs/jobs.go`):

- `Enqueue` inserts with `ON CONFLICT (dedupe_key) DO NOTHING`; `max_attempts` defaults to 5.
- `RunOne` claims one job atomically:

  ```sql
  UPDATE jobs SET status = 'running', … WHERE id = (
    SELECT id FROM jobs
    WHERE status = 'queued' AND run_at <= now() AND kind = ANY($2)
    ORDER BY run_at, id FOR UPDATE SKIP LOCKED LIMIT 1)
  ```

- Outcomes:
  - success sets `done`;
  - a `jobs.Permanent` error or exhausted attempts set `dead`;
  - other errors requeue with exponential backoff (about 2^attempt seconds, jitter 0.8–1.2, capped at 10 minutes).
- A reaper runs every minute and requeues `running` jobs whose `locked_at` is older than 10 minutes, which covers crashed workers.
- Workers poll every 500 ms and back off to 5 s when idle.
- Admins can list jobs and retry them (`GET /api/v1/admin/jobs`, `POST /api/v1/admin/jobs/{id}/retry`).

**Periodic tasks** (`internal/jobs/scheduler.go`, `internal/app/app.go`):

- The scheduler ticks every 15 s and enqueues `periodic:<kind>:<bucket>`. The unique dedupe key means exactly one job per bucket even with several schedulers.
- Registered tasks:

  | Task | Interval |
  |---|---|
  | Booking expiry | 5 min |
  | Payment reconciliation | 10 min |
  | `maintenance.retention` | 24 h |
  | Embedding backfill | 1 h |
  | Review-analysis backfill | 5 min |
  | Analytics model training | 24 h |
  | Fraud scan | 6 h |

- Workers run inside the API process when `WORKERS_ENABLED=true` (the default). `cmd/worker` runs workers only.

## 15. Data retention

`EnforceRetention` in `internal/app/app.go` runs as the periodic task `maintenance.retention` every 24 h and executes these deletes (tested by `TestRetentionAndAccountDeletion`):

| Table | Rows deleted |
|---|---|
| `outbox_events` | dispatched more than 7 days ago |
| `jobs` | `status = 'done'` and completed more than 7 days ago |
| `idempotency_keys` | created more than 2 days ago |
| `search_history` | older than 180 days |
| `notifications` | read more than 90 days ago |
| `email_messages` | older than 30 days |
| `user_tokens` | expired more than 7 days ago |
| `refresh_tokens` | expired |
| `auth_sessions` | expired more than 30 days ago |
| `ai_usage_logs` | older than 365 days |
| `ai_pending_actions` | expired more than 7 days ago |
| `ai_tool_calls` | older than 90 days |
| `recommendation_events` | older than 180 days |
| `jobs` | `status = 'dead'` and last updated more than 30 days ago |
| `webhook_events` | processed more than 90 days ago (payment outcomes live in `payments`/`refunds`; unprocessed events are kept) |
| `embeddings` | rows whose service, document chunk or ticket no longer exists |

**Account deletion** (`internal/user/user.go`) additionally deletes the user's favourites, search history, conversations, notifications, recommendation events and pending AI actions, and clears `ai_tool_calls.args` and `user_id` for the user's tool calls.

**Kept on purpose:**

- `audit_logs`: the append-only security and financial trail;
- `conversations` and `conversation_messages`: removed when the user deletes a conversation or the account;
- `booking_status_history` and `review_analyses`: part of the booking and review records.

## 16. Known gaps and observations

These are facts observed in the code, recorded so they can be fixed or accepted deliberately.

1. **Flagged reviews stay public.** Reviews flagged by three user reports remain visible (`status IN ('published','flagged')`) until an admin hides them; this is intended (`publicStatus` comment). The partial indexes were aligned with that predicate in migration 0007.
2. **Unused enum values.**
   - `recommendation_events.event = 'book'` is allowed by the CHECK, but `POST /recommendations/events` accepts only `impression` and `click`, and nothing else writes `book`.
   - `fraud_flags.subject_type = 'payment'` is allowed, but no fraud rule emits it.
3. **`embeddings` has no FK.** Deleting a service, chunk or ticket leaves its vector behind until the daily retention job removes orphans (section 15).
4. **`ai_tool_calls.args` outlives a deleted conversation** (its FK is `SET NULL`) for up to 90 days; account deletion clears it immediately.
5. **pgvector is decided at migration time.** A database first migrated without pgvector keeps `real[]` after the extension is installed.
6. **Doc references in code** (`internal/app/app.go`, `internal/booking/service.go`) now point at existing files.
