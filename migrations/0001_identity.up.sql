-- 0001: extensions, shared helpers, users, profiles, sessions.

CREATE EXTENSION IF NOT EXISTS citext;      -- case-insensitive email column
CREATE EXTENSION IF NOT EXISTS pg_trgm;     -- trigram similarity for typo-tolerant search
CREATE EXTENSION IF NOT EXISTS btree_gist;  -- lets GiST exclusion constraints compare uuid with "="

-- Keeps updated_at honest without relying on every UPDATE statement to set it.
CREATE OR REPLACE FUNCTION set_updated_at() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := now();
    RETURN NEW;
END;
$$;

-- array_to_string is only STABLE; generated columns need IMMUTABLE functions.
-- For text[] the result is deterministic, so this wrapper is safe.
CREATE OR REPLACE FUNCTION ss_text_array_to_string(text[]) RETURNS text
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$ SELECT coalesce(array_to_string($1, ' '), '') $$;

CREATE TABLE users (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email               citext      NOT NULL UNIQUE,
    password_hash       text        NOT NULL,
    role                text        NOT NULL CHECK (role IN ('customer', 'provider', 'admin')),
    status              text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended', 'deleted')),
    full_name           text        NOT NULL CHECK (char_length(full_name) BETWEEN 1 AND 120),
    phone               text,
    avatar_url          text,
    email_verified_at   timestamptz,
    last_login_at       timestamptz,
    failed_login_count  integer     NOT NULL DEFAULT 0,
    locked_until        timestamptz,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    deleted_at          timestamptz
);
CREATE INDEX users_role_status_idx ON users (role, status);
CREATE INDEX users_created_at_idx ON users (created_at);
CREATE INDEX users_name_trgm_idx ON users USING gin (full_name gin_trgm_ops);
CREATE TRIGGER users_updated_at BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE customer_profiles (
    user_id             uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    city                text        NOT NULL DEFAULT '',
    address             text        NOT NULL DEFAULT '',
    preferred_language  text        NOT NULL DEFAULT 'en' CHECK (preferred_language IN ('en', 'bn')),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER customer_profiles_updated_at BEFORE UPDATE ON customer_profiles FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE provider_profiles (
    id                     uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id                uuid        NOT NULL UNIQUE REFERENCES users (id) ON DELETE CASCADE,
    business_name          text        NOT NULL CHECK (char_length(business_name) BETWEEN 2 AND 120),
    slug                   text        NOT NULL UNIQUE,
    bio                    text        NOT NULL DEFAULT '',
    city                   text        NOT NULL DEFAULT '',
    service_areas          text[]      NOT NULL DEFAULT '{}',
    years_experience       integer     NOT NULL DEFAULT 0 CHECK (years_experience BETWEEN 0 AND 80),
    timezone               text        NOT NULL DEFAULT 'Asia/Dhaka',
    verification_status    text        NOT NULL DEFAULT 'unsubmitted'
                           CHECK (verification_status IN ('unsubmitted', 'pending', 'approved', 'rejected')),
    verified_at            timestamptz,
    rating_avg             numeric(3, 2) NOT NULL DEFAULT 0,
    rating_count           integer     NOT NULL DEFAULT 0,
    completed_bookings     integer     NOT NULL DEFAULT 0,
    min_notice_minutes     integer     NOT NULL DEFAULT 120 CHECK (min_notice_minutes BETWEEN 0 AND 10080),
    booking_horizon_days   integer     NOT NULL DEFAULT 60 CHECK (booking_horizon_days BETWEEN 1 AND 365),
    slot_interval_minutes  integer     NOT NULL DEFAULT 30 CHECK (slot_interval_minutes IN (15, 30, 60)),
    created_at             timestamptz NOT NULL DEFAULT now(),
    updated_at             timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX provider_profiles_status_city_idx ON provider_profiles (verification_status, lower(city));
CREATE INDEX provider_profiles_name_trgm_idx ON provider_profiles USING gin (business_name gin_trgm_ops);
CREATE TRIGGER provider_profiles_updated_at BEFORE UPDATE ON provider_profiles FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE provider_verifications (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_id    uuid        NOT NULL REFERENCES provider_profiles (id) ON DELETE CASCADE,
    document_type  text        NOT NULL CHECK (document_type IN ('national_id', 'trade_license', 'certificate', 'other')),
    file_key       text        NOT NULL,
    file_name      text        NOT NULL,
    content_type   text        NOT NULL,
    size_bytes     integer     NOT NULL CHECK (size_bytes > 0),
    status         text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    reviewer_id    uuid REFERENCES users (id),
    review_note    text,
    reviewed_at    timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX provider_verifications_provider_idx ON provider_verifications (provider_id, created_at DESC);
CREATE INDEX provider_verifications_pending_idx ON provider_verifications (created_at) WHERE status = 'pending';

-- One row per login. JWT access tokens carry the session id (sid).
CREATE TABLE auth_sessions (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    user_agent    text        NOT NULL DEFAULT '',
    ip            text        NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_seen_at  timestamptz NOT NULL DEFAULT now(),
    expires_at    timestamptz NOT NULL,
    revoked_at    timestamptz,
    revoked_reason text
);
CREATE INDEX auth_sessions_user_idx ON auth_sessions (user_id) WHERE revoked_at IS NULL;

-- Refresh tokens rotate on every use. A token that is presented twice means it was copied:
-- the whole session (token family) is revoked.
CREATE TABLE refresh_tokens (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id  uuid        NOT NULL REFERENCES auth_sessions (id) ON DELETE CASCADE,
    token_hash  bytea       NOT NULL UNIQUE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL,
    used_at     timestamptz
);
CREATE INDEX refresh_tokens_session_idx ON refresh_tokens (session_id);

-- Single-use tokens for email verification and password reset (only hashes stored).
CREATE TABLE user_tokens (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    purpose     text        NOT NULL CHECK (purpose IN ('email_verification', 'password_reset')),
    token_hash  bytea       NOT NULL UNIQUE,
    expires_at  timestamptz NOT NULL,
    used_at     timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX user_tokens_user_purpose_idx ON user_tokens (user_id, purpose);
