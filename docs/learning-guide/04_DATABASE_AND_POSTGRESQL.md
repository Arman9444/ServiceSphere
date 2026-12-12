# 04 — Database and PostgreSQL

## What problem it solves

The database is the **memory** of the system. Servers restart and caches get wiped, but the database must stay correct. A good schema:

- makes invalid data **impossible to store**, not just unlikely,
- answers the questions the product asks, fast,
- can evolve safely over time (migrations),
- survives many requests writing at the same time (chapter 05).

ServiceSphere uses **PostgreSQL** for everything durable: users, bookings, payments, the event outbox, the job queue, AI usage logs and even the vector embeddings.

## How ServiceSphere does it

### 1. Migrations: numbered, embedded, append-only

The schema lives in `migrations/` as plain SQL files:

| File | Main tables |
|---|---|
| `0001_identity.up.sql` | extensions, `users`, `customer_profiles`, `provider_profiles`, `provider_verifications`, `auth_sessions`, `refresh_tokens`, `user_tokens` |
| `0002_catalog.up.sql` | `service_categories`, `services`, `service_images`, `provider_availability`, `availability_exceptions`, favourites |
| `0003_bookings_payments.up.sql` | `bookings` (with the overlap constraint), `booking_status_history`, `payments`, `refunds`, `webhook_events`, `sandbox_checkout_sessions`, `idempotency_keys` |
| `0004_reviews_support.up.sql` | `reviews`, `review_reports`, `review_analyses`, `support_tickets`, `ticket_messages`, `disputes` |
| `0005_platform.up.sql` | `notifications`, `email_messages`, `outbox_events`, `jobs`, `audit_logs`, `announcements`, `search_history`, `recommendation_events`, `fraud_flags`, `ml_models` |
| `0006_ai.up.sql` | `ai_settings`, `ai_usage_logs`, `conversations`, `conversation_messages`, `ai_pending_actions`, `ai_tool_calls`, `knowledge_documents`, `document_chunks`, `embeddings` |

The migrator is small and lives in `internal/platform/database/migrate.go` (ADR-005). Its main steps:

1. **Load** the files from the embedded filesystem. The file names must match `^(\d{4})_([a-z0-9_]+)\.up\.sql$`, and duplicate version numbers are rejected.
2. **Lock**: take a PostgreSQL *advisory lock*, so two API instances starting at the same time do not both run migrations:
   ```go
   // Session-level advisory lock: held by this connection until unlocked.
   if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLockID); err != nil {
   ```
3. **Track**: create `schema_migrations (version, name, applied_at)` if it does not exist.
4. **Apply**: run each pending file **in its own transaction together with its `schema_migrations` row**. A migration is either fully applied and recorded, or not at all.

PostgreSQL supports transactional DDL (`CREATE TABLE` can be rolled back), which is what makes step 4 safe. Many other databases cannot do this.

### 2. Constraints: let the database say "no"

Look at `users` in `0001_identity.up.sql`:

```sql
CREATE TABLE users (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email               citext      NOT NULL UNIQUE,
    password_hash       text        NOT NULL,
    role                text        NOT NULL CHECK (role IN ('customer', 'provider', 'admin')),
    status              text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended', 'deleted')),
    full_name           text        NOT NULL CHECK (char_length(full_name) BETWEEN 1 AND 120),
    ...
```

- `citext` (case-insensitive text) means `Alice@x.com` and `alice@x.com` collide on the `UNIQUE` index. You cannot register twice with different capitalisation.
- `CHECK` constraints keep enum-like columns honest even if a buggy code path writes directly.
- `uuid` primary keys can be generated anywhere and do not reveal how many users exist.

The most important constraint in the project is in `0003_bookings_payments.up.sql`:

```sql
-- THE double-booking guard: no two "slot-holding" bookings of one provider may overlap in time.
-- '[)' = start inclusive, end exclusive, so 10:00-11:00 and 11:00-12:00 do not conflict.
CONSTRAINT bookings_no_overlap EXCLUDE USING gist (
    provider_id WITH =,
    tstzrange(starts_at, ends_at, '[)') WITH &&
) WHERE (status IN ('pending', 'accepted', 'confirmed', 'in_progress'))
```

An **exclusion constraint** generalises `UNIQUE`. Instead of "no two rows are equal", it says "no two rows have the same `provider_id` AND overlapping (`&&`) time ranges". The `WHERE` makes it *partial*, so cancelled or expired bookings no longer block the slot. The `btree_gist` extension (enabled in 0001) is what lets a GiST index compare a `uuid` with `=`. Chapter 05 shows how the Go code reacts when this constraint fires.

### 3. Partial unique indexes: "only one *active* X"

Partial unique indexes appear several times:

```sql
-- 0003: at most one live payment per booking (failed ones don't count)
CREATE UNIQUE INDEX payments_one_live_per_booking ON payments (booking_id)
    WHERE status IN ('pending', 'succeeded', 'refunded', 'partially_refunded');
```

Similar ideas appear elsewhere: one *open* dispute per booking (0004), one *open* fraud flag per subject and rule (0005), `reviews.booking_id UNIQUE` (one review per booking), and `notifications UNIQUE(user_id, dedupe_key)`.

### 4. Generated columns and full-text search

`services` has a stored, generated `tsvector` column:

```sql
search_tsv tsvector GENERATED ALWAYS AS (
    setweight(to_tsvector('english', coalesce(title, '')), 'A') ||
    setweight(to_tsvector('english', ss_text_array_to_string(tags)), 'B') ||
    setweight(to_tsvector('english', coalesce(description, '')), 'C')
) STORED,
```

PostgreSQL keeps it up to date automatically. A match in the title (weight A) ranks higher than one in the description (C). It is indexed with GIN:

```sql
CREATE INDEX services_search_tsv_idx ON services USING gin (search_tsv);
CREATE INDEX services_title_trgm_idx ON services USING gin (title gin_trgm_ops);
```

The second index uses **trigrams** (`pg_trgm`) for typo tolerance: `similarity('AC repiar', 'AC Repair')` is still high. A generated column may only call `IMMUTABLE` functions, which is why 0001 defines the helper `ss_text_array_to_string` as `IMMUTABLE`. `document_chunks` in 0006 uses the same pattern for the knowledge base.

### 5. Timestamps, time zones and soft deletes

- Every time column is `timestamptz`. `database.Connect` sets each connection's time zone to UTC: "conversion to the provider's local time happens in Go."
- A trigger function `set_updated_at()` (0001) keeps `updated_at` correct without every `UPDATE` having to remember it.
- `services` has `deleted_at` for **soft delete**. The comment explains why: "bookings, reviews and payments keep referencing historical services."

### 6. Money as integers

`price_cents bigint NOT NULL CHECK (price_cents >= 0)`. Money is stored in minor units (poisha) as integers (ADR-014). The platform fee is computed with integer maths in basis points: `fee := si.PriceCents * int64(s.feeBps) / 10_000` (`internal/booking/service.go`). Floats are never used for money, because `0.1 + 0.2 != 0.3`.

### 7. Optional pgvector with a fallback

`0006_ai.up.sql` contains a `DO $$ ... $$` block. It tries `CREATE EXTENSION vector` and, if that fails, prints a notice and creates the `embeddings` table with a `real[]` column instead:

```sql
-- Uses pgvector when the extension is installed (production / Docker / CI),
-- otherwise a real[] column so the app still runs on a plain PostgreSQL (see ADR-013).
```

With pgvector you get `embedding vector(768)` plus partial **HNSW** indexes per entity type (`service`, `chunk`, `ticket`). Without it you get `real[] CHECK (array_length(embedding, 1) = 768)`, and the Go code does the similarity search itself (chapter 11).

### 8. Talking to PostgreSQL from Go: pgx

`internal/platform/database/database.go`:

```go
cfg.MaxConns = maxConns
cfg.MinConns = minConns
cfg.MaxConnLifetime = time.Hour
cfg.MaxConnIdleTime = 15 * time.Minute
cfg.HealthCheckPeriod = 30 * time.Second
// Every connection uses UTC; conversion to the provider's local time happens in Go.
cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
cfg.ConnConfig.RuntimeParams["application_name"] = "servicesphere"
```

- A **connection pool** reuses connections, because opening one costs a network round-trip plus authentication. `DB_MAX_CONNS` defaults to 20.
- `application_name` makes the app's connections visible in `pg_stat_activity`.
- Queries use **placeholders** (`$1, $2`), never string concatenation of user input. This is the defence against SQL injection. (The search module builds SQL text dynamically, but only from fixed fragments, and every user value still goes through a `$n` argument; see `kf.arg(...)` in `internal/search/search.go`.)

### 9. Mapping database errors to business errors

`database.go` names the SQLSTATE codes the app reacts to:

| Code | Meaning | Helper |
|---|---|---|
| `23505` | unique violation | `IsUniqueViolation` |
| `23503` | foreign-key violation | — |
| `23514` | check violation | — |
| `23P01` | exclusion violation | `IsExclusionViolation` |
| `40001` / `40P01` | serialization failure / deadlock | — |

For example, `auth/repository.go` turns a unique violation on `users.email` into an `email_taken` error, and `booking/service.go` turns `23P01` into `slot_unavailable`.

## Why this design over alternatives

- **Constraints in the database, not only in Go:** application checks have race windows (chapter 05) and can be bypassed by a new code path, a script or an admin's manual SQL. Constraints cannot.
- **Hand-written SQL over an ORM** (ADR-004): exclusion constraints, `SKIP LOCKED`, `tsvector`, trigram similarity and `RETURNING` are first-class in SQL and awkward in most ORMs.
- **An in-house migrator over a library**: about 150 lines, embedded files, advisory lock, one transaction per file. The trade-off is that there are no "down" migrations. Fixes go forward as new files.
- **PostgreSQL for search and vectors** instead of Elasticsearch and a vector database: one system to back up and operate. At this scale, GIN, trigram and HNSW indexes are enough.

## Common mistakes

- **Checking uniqueness with a `SELECT` before the `INSERT`.** Two requests can both see "no row" and both insert. Use a `UNIQUE` constraint and handle `23505`.
- **Editing an already-applied migration.** Other databases have already run the old version, so the schemas silently diverge. Always add a new file.
- **Using `timestamp` (without time zone).** It is ambiguous across time zones. Use `timestamptz` and keep the DB session in UTC.
- **Storing money as `float` or `numeric` then mixing with floats in code.** Use integer minor units end to end.
- **Hard-deleting rows other tables point to.** History breaks, and foreign keys either block the delete or cascade too much. Consider soft delete.
- **Forgetting indexes for your `WHERE` clauses**, or adding indexes nobody uses (each index slows writes).

## Try it yourself

1. Connect with `psql` and run `\d bookings`. Find `bookings_no_overlap` in the output.
2. Insert two overlapping bookings for the same provider by hand (copy the pattern from `TestExclusionConstraintIsFinalGuard` in `internal/booking/booking_integration_test.go`) and read the `23P01` error.
3. Run `EXPLAIN ANALYZE SELECT id FROM services WHERE search_tsv @@ to_tsquery('english','repair');` before and after seeding. Is the GIN index used?
4. Try `SELECT similarity('AC repiar', 'AC Repair');`.
5. Run `SELECT version, name, applied_at FROM schema_migrations;`.

## Further reading

`docs/database/DATABASE.md` is the project's own database reference: ER diagrams, constraints, indexes and the retention policy.

## Self-check questions

1. What does the `'[)'` in `tstzrange(starts_at, ends_at, '[)')` mean, and why is it important for back-to-back bookings?
2. Why is `bookings_no_overlap` a *partial* constraint (`WHERE status IN ...`)?
3. Why does the migrator take an advisory lock?
4. Give one advantage and one disadvantage of a stored generated `tsvector` column.
5. What happens to the `embeddings` table when the pgvector extension is not installed?
