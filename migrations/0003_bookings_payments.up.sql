-- 0003: bookings (with double-booking exclusion constraint), payments, refunds, webhooks, idempotency.

CREATE TABLE bookings (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    reference            text        NOT NULL UNIQUE,
    customer_id          uuid        NOT NULL REFERENCES users (id),
    provider_id          uuid        NOT NULL REFERENCES provider_profiles (id),
    service_id           uuid        NOT NULL REFERENCES services (id),
    service_title        text        NOT NULL,           -- snapshot at booking time
    starts_at            timestamptz NOT NULL,
    ends_at              timestamptz NOT NULL,
    status               text        NOT NULL CHECK (status IN (
                             'pending', 'accepted', 'rejected', 'confirmed', 'in_progress',
                             'completed', 'cancelled', 'disputed', 'expired')),
    price_cents          bigint      NOT NULL CHECK (price_cents >= 0),   -- snapshot at booking time
    platform_fee_cents   bigint      NOT NULL DEFAULT 0 CHECK (platform_fee_cents >= 0),
    currency             char(3)     NOT NULL DEFAULT 'BDT',
    customer_notes       text        NOT NULL DEFAULT '' CHECK (char_length(customer_notes) <= 1000),
    address              text        NOT NULL DEFAULT '' CHECK (char_length(address) <= 300),
    source               text        NOT NULL DEFAULT 'web' CHECK (source IN ('web', 'assistant')),
    cancellation_reason  text,
    cancelled_by         uuid REFERENCES users (id),
    accepted_at          timestamptz,
    confirmed_at         timestamptz,
    started_at           timestamptz,
    completed_at         timestamptz,
    cancelled_at         timestamptz,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    CHECK (ends_at > starts_at),
    -- THE double-booking guard: no two "slot-holding" bookings of one provider may overlap in time.
    -- '[)' = start inclusive, end exclusive, so 10:00-11:00 and 11:00-12:00 do not conflict.
    CONSTRAINT bookings_no_overlap EXCLUDE USING gist (
        provider_id WITH =,
        tstzrange(starts_at, ends_at, '[)') WITH &&
    ) WHERE (status IN ('pending', 'accepted', 'confirmed', 'in_progress'))
);
CREATE INDEX bookings_customer_idx ON bookings (customer_id, starts_at DESC);
CREATE INDEX bookings_provider_idx ON bookings (provider_id, starts_at);
CREATE INDEX bookings_service_idx ON bookings (service_id);
CREATE INDEX bookings_status_starts_idx ON bookings (status, starts_at);
CREATE INDEX bookings_created_idx ON bookings (created_at);
CREATE TRIGGER bookings_updated_at BEFORE UPDATE ON bookings FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE booking_status_history (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    booking_id   uuid        NOT NULL REFERENCES bookings (id) ON DELETE CASCADE,
    from_status  text,
    to_status    text        NOT NULL,
    actor_id     uuid REFERENCES users (id),
    actor_role   text        NOT NULL,     -- customer | provider | admin | system
    reason       text        NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX booking_status_history_booking_idx ON booking_status_history (booking_id, id);

CREATE TABLE payments (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    booking_id          uuid        NOT NULL REFERENCES bookings (id),
    customer_id         uuid        NOT NULL REFERENCES users (id),
    amount_cents        bigint      NOT NULL CHECK (amount_cents > 0),
    currency            char(3)     NOT NULL DEFAULT 'BDT',
    status              text        NOT NULL CHECK (status IN (
                            'pending', 'succeeded', 'failed', 'cancelled', 'refunded', 'partially_refunded')),
    gateway             text        NOT NULL,
    gateway_session_id  text,
    gateway_payment_id  text,
    checkout_url        text,
    refunded_cents      bigint      NOT NULL DEFAULT 0,
    failure_reason      text,
    paid_at             timestamptz,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    CHECK (refunded_cents >= 0 AND refunded_cents <= amount_cents),
    UNIQUE (gateway, gateway_session_id)
);
-- At most one live payment per booking; failed/cancelled attempts may be retried.
CREATE UNIQUE INDEX payments_one_live_per_booking ON payments (booking_id)
    WHERE status IN ('pending', 'succeeded', 'refunded', 'partially_refunded');
CREATE INDEX payments_customer_idx ON payments (customer_id, created_at DESC);
CREATE INDEX payments_status_idx ON payments (status, created_at);
CREATE TRIGGER payments_updated_at BEFORE UPDATE ON payments FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE refunds (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    payment_id         uuid        NOT NULL REFERENCES payments (id),
    booking_id         uuid        NOT NULL REFERENCES bookings (id),
    amount_cents       bigint      NOT NULL CHECK (amount_cents > 0),
    status             text        NOT NULL CHECK (status IN (
                           'requested', 'approved', 'processing', 'succeeded', 'rejected', 'failed')),
    reason             text        NOT NULL,
    policy             text        NOT NULL DEFAULT 'manual',
    requested_by       uuid REFERENCES users (id),
    decided_by         uuid REFERENCES users (id),
    decision_note      text,
    decided_at         timestamptz,
    gateway_refund_id  text,
    failure_reason     text,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX refunds_status_idx ON refunds (status, created_at);
CREATE INDEX refunds_payment_idx ON refunds (payment_id);
CREATE TRIGGER refunds_updated_at BEFORE UPDATE ON refunds FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Every webhook delivery is recorded; UNIQUE(gateway, event_id) makes re-deliveries harmless.
CREATE TABLE webhook_events (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    gateway       text        NOT NULL,
    event_id      text        NOT NULL,
    event_type    text        NOT NULL,
    payload       jsonb       NOT NULL,
    received_at   timestamptz NOT NULL DEFAULT now(),
    processed_at  timestamptz,
    error         text,
    UNIQUE (gateway, event_id)
);

-- State owned by the in-repo sandbox gateway (it plays the role of an external PSP).
CREATE TABLE sandbox_checkout_sessions (
    id            text PRIMARY KEY,
    amount_cents  bigint      NOT NULL,
    currency      char(3)     NOT NULL,
    reference     text        NOT NULL,      -- our payment id
    description   text        NOT NULL DEFAULT '',
    status        text        NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'paid', 'failed', 'expired')),
    refunded_cents bigint     NOT NULL DEFAULT 0,
    created_at    timestamptz NOT NULL DEFAULT now(),
    completed_at  timestamptz
);

-- Idempotency-Key support for unsafe POST endpoints (booking creation, payment initiation).
CREATE TABLE idempotency_keys (
    user_id        uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    key            text        NOT NULL CHECK (char_length(key) BETWEEN 8 AND 128),
    request_hash   bytea       NOT NULL,
    status_code    integer,
    response_body  bytea,
    created_at     timestamptz NOT NULL DEFAULT now(),
    completed_at   timestamptz,
    PRIMARY KEY (user_id, key)
);
CREATE INDEX idempotency_keys_created_idx ON idempotency_keys (created_at);
