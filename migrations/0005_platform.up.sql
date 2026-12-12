-- 0005: notifications, email log, transactional outbox, job queue, audit log, announcements,
--       search history, recommendation events, fraud flags, ML model registry.

CREATE TABLE notifications (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    type        text        NOT NULL,
    title       text        NOT NULL,
    body        text        NOT NULL DEFAULT '',
    data        jsonb       NOT NULL DEFAULT '{}',
    dedupe_key  text,                       -- makes at-least-once job delivery idempotent
    read_at     timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, dedupe_key)
);
CREATE INDEX notifications_user_idx ON notifications (user_id, created_at DESC);
CREATE INDEX notifications_unread_idx ON notifications (user_id) WHERE read_at IS NULL;

CREATE TABLE email_messages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    to_email    text        NOT NULL,
    subject     text        NOT NULL,
    body_text   text        NOT NULL,
    template    text        NOT NULL DEFAULT '',
    status      text        NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'sent', 'failed')),
    error       text,
    dedupe_key  text UNIQUE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    sent_at     timestamptz
);
CREATE INDEX email_messages_created_idx ON email_messages (created_at);

-- Transactional outbox: written in the same transaction as the business change.
CREATE TABLE outbox_events (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_type      text        NOT NULL,
    aggregate_type  text        NOT NULL,
    aggregate_id    text        NOT NULL,
    payload         jsonb       NOT NULL DEFAULT '{}',
    created_at      timestamptz NOT NULL DEFAULT now(),
    dispatched_at   timestamptz
);
CREATE INDEX outbox_events_pending_idx ON outbox_events (id) WHERE dispatched_at IS NULL;

-- Durable job queue. Workers claim rows with FOR UPDATE SKIP LOCKED.
CREATE TABLE jobs (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind          text        NOT NULL,
    payload       jsonb       NOT NULL DEFAULT '{}',
    status        text        NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'dead')),
    attempts      integer     NOT NULL DEFAULT 0,
    max_attempts  integer     NOT NULL DEFAULT 5,
    run_at        timestamptz NOT NULL DEFAULT now(),
    locked_at     timestamptz,
    locked_by     text,
    last_error    text,
    dedupe_key    text UNIQUE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    completed_at  timestamptz
);
CREATE INDEX jobs_ready_idx ON jobs (run_at) WHERE status = 'queued';
CREATE INDEX jobs_running_idx ON jobs (locked_at) WHERE status = 'running';
CREATE INDEX jobs_status_kind_idx ON jobs (status, kind);
CREATE TRIGGER jobs_updated_at BEFORE UPDATE ON jobs FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE audit_logs (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor_id     uuid REFERENCES users (id) ON DELETE SET NULL,
    actor_role   text        NOT NULL DEFAULT 'system',
    action       text        NOT NULL,
    entity_type  text        NOT NULL DEFAULT '',
    entity_id    text        NOT NULL DEFAULT '',
    metadata     jsonb       NOT NULL DEFAULT '{}',
    ip           text        NOT NULL DEFAULT '',
    request_id   text        NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_logs_created_idx ON audit_logs (created_at DESC);
CREATE INDEX audit_logs_entity_idx ON audit_logs (entity_type, entity_id);
CREATE INDEX audit_logs_actor_idx ON audit_logs (actor_id, created_at DESC);

CREATE TABLE announcements (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    title       text        NOT NULL CHECK (char_length(title) BETWEEN 3 AND 160),
    body        text        NOT NULL CHECK (char_length(body) BETWEEN 1 AND 4000),
    audience    text        NOT NULL DEFAULT 'all' CHECK (audience IN ('all', 'customer', 'provider')),
    is_active   boolean     NOT NULL DEFAULT true,
    starts_at   timestamptz NOT NULL DEFAULT now(),
    ends_at     timestamptz,
    created_by  uuid REFERENCES users (id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER announcements_updated_at BEFORE UPDATE ON announcements FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE search_history (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id        uuid REFERENCES users (id) ON DELETE CASCADE,
    query          text        NOT NULL,
    filters        jsonb       NOT NULL DEFAULT '{}',
    mode           text        NOT NULL DEFAULT 'hybrid',
    results_count  integer     NOT NULL DEFAULT 0,
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX search_history_user_idx ON search_history (user_id, created_at DESC);
CREATE INDEX search_history_created_idx ON search_history (created_at);

CREATE TABLE recommendation_events (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id     uuid REFERENCES users (id) ON DELETE CASCADE,
    service_id  uuid        NOT NULL REFERENCES services (id) ON DELETE CASCADE,
    event       text        NOT NULL CHECK (event IN ('impression', 'click', 'book')),
    strategy    text        NOT NULL DEFAULT '',
    position    integer,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX recommendation_events_user_idx ON recommendation_events (user_id, created_at DESC);
CREATE INDEX recommendation_events_service_idx ON recommendation_events (service_id, event);

-- Suspicious activity for HUMAN review (AI feature 12). Never auto-bans.
CREATE TABLE fraud_flags (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    subject_type  text        NOT NULL CHECK (subject_type IN ('user', 'provider', 'review', 'payment')),
    subject_id    uuid        NOT NULL,
    rule          text        NOT NULL,
    severity      text        NOT NULL CHECK (severity IN ('low', 'medium', 'high')),
    score         real        NOT NULL DEFAULT 0,
    details       jsonb       NOT NULL DEFAULT '{}',
    status        text        NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'dismissed', 'confirmed')),
    reviewed_by   uuid REFERENCES users (id),
    review_note   text,
    reviewed_at   timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX fraud_flags_one_open ON fraud_flags (subject_type, subject_id, rule) WHERE status = 'open';
CREATE INDEX fraud_flags_status_idx ON fraud_flags (status, severity, created_at DESC);

-- Small registry for models trained inside the app (e.g. cancellation-probability logistic regression).
CREATE TABLE ml_models (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name          text        NOT NULL,
    version       integer     NOT NULL,
    params        jsonb       NOT NULL,
    metrics       jsonb       NOT NULL DEFAULT '{}',
    sample_count  integer     NOT NULL,
    trained_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (name, version)
);
