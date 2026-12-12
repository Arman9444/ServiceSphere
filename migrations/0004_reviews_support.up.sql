-- 0004: reviews, moderation, support tickets, disputes.

CREATE TABLE reviews (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    booking_id         uuid        NOT NULL UNIQUE REFERENCES bookings (id),   -- one review per booking
    customer_id        uuid        NOT NULL REFERENCES users (id),
    provider_id        uuid        NOT NULL REFERENCES provider_profiles (id),
    service_id         uuid        NOT NULL REFERENCES services (id),
    rating             smallint    NOT NULL CHECK (rating BETWEEN 1 AND 5),
    comment            text        NOT NULL DEFAULT '' CHECK (char_length(comment) <= 2000),
    status             text        NOT NULL DEFAULT 'published' CHECK (status IN ('published', 'hidden', 'flagged')),
    provider_response  text CHECK (char_length(provider_response) <= 1000),
    responded_at       timestamptz,
    moderation_note    text,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX reviews_provider_idx ON reviews (provider_id, created_at DESC) WHERE status = 'published';
CREATE INDEX reviews_service_idx ON reviews (service_id) WHERE status = 'published';
CREATE INDEX reviews_customer_idx ON reviews (customer_id);
CREATE INDEX reviews_status_idx ON reviews (status, created_at);
CREATE TRIGGER reviews_updated_at BEFORE UPDATE ON reviews FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE review_reports (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    review_id    uuid        NOT NULL REFERENCES reviews (id) ON DELETE CASCADE,
    reporter_id  uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    reason       text        NOT NULL CHECK (char_length(reason) BETWEEN 3 AND 500),
    status       text        NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (review_id, reporter_id)
);

-- Output of the review analyzer (AI feature 4). One row per review, replaced on re-analysis.
CREATE TABLE review_analyses (
    review_id     uuid PRIMARY KEY REFERENCES reviews (id) ON DELETE CASCADE,
    sentiment     text        NOT NULL CHECK (sentiment IN ('positive', 'neutral', 'negative')),
    score         real        NOT NULL,            -- -1 .. 1
    aspects       jsonb       NOT NULL DEFAULT '[]', -- [{aspect, sentiment, score, evidence}]
    topics        text[]      NOT NULL DEFAULT '{}',
    is_complaint  boolean     NOT NULL DEFAULT false,
    summary       text        NOT NULL DEFAULT '',
    engine        text        NOT NULL,             -- llm | baseline
    model         text        NOT NULL DEFAULT '',
    analyzed_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE support_tickets (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    reference         text        NOT NULL UNIQUE,
    requester_id      uuid        NOT NULL REFERENCES users (id),
    booking_id        uuid REFERENCES bookings (id),
    subject           text        NOT NULL CHECK (char_length(subject) BETWEEN 3 AND 200),
    status            text        NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'pending', 'resolved', 'closed')),
    category          text        NOT NULL DEFAULT 'other' CHECK (category IN (
                          'booking', 'payment', 'refund', 'account', 'technical', 'provider_conduct', 'safety', 'other')),
    urgency           text        NOT NULL DEFAULT 'medium' CHECK (urgency IN ('low', 'medium', 'high', 'critical')),
    department        text        NOT NULL DEFAULT 'general' CHECK (department IN (
                          'general', 'billing', 'operations', 'trust_safety', 'technical')),
    assignee_id       uuid REFERENCES users (id),
    ai_summary        text        NOT NULL DEFAULT '',
    ai_engine         text        NOT NULL DEFAULT '',
    duplicate_of      uuid REFERENCES support_tickets (id),
    last_message_at   timestamptz NOT NULL DEFAULT now(),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX support_tickets_requester_idx ON support_tickets (requester_id, created_at DESC);
CREATE INDEX support_tickets_queue_idx ON support_tickets (status, urgency, last_message_at DESC);
CREATE TRIGGER support_tickets_updated_at BEFORE UPDATE ON support_tickets FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE ticket_messages (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id    uuid        NOT NULL REFERENCES support_tickets (id) ON DELETE CASCADE,
    author_id    uuid        NOT NULL REFERENCES users (id),
    author_role  text        NOT NULL,
    body         text        NOT NULL CHECK (char_length(body) BETWEEN 1 AND 5000),
    is_internal  boolean     NOT NULL DEFAULT false,   -- admin-only notes
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ticket_messages_ticket_idx ON ticket_messages (ticket_id, created_at);

CREATE TABLE disputes (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    booking_id       uuid        NOT NULL REFERENCES bookings (id),
    opened_by        uuid        NOT NULL REFERENCES users (id),
    ticket_id        uuid REFERENCES support_tickets (id),
    reason           text        NOT NULL CHECK (reason IN (
                         'no_show', 'poor_quality', 'incomplete_work', 'overcharged', 'damage', 'other')),
    details          text        NOT NULL CHECK (char_length(details) BETWEEN 10 AND 3000),
    status           text        NOT NULL DEFAULT 'open' CHECK (status IN (
                         'open', 'under_review', 'resolved_refund', 'resolved_no_refund')),
    resolution_note  text,
    refund_id        uuid REFERENCES refunds (id),
    decided_by       uuid REFERENCES users (id),
    decided_at       timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
-- Only one unresolved dispute per booking.
CREATE UNIQUE INDEX disputes_one_open_per_booking ON disputes (booking_id) WHERE status IN ('open', 'under_review');
CREATE INDEX disputes_status_idx ON disputes (status, created_at);
CREATE TRIGGER disputes_updated_at BEFORE UPDATE ON disputes FOR EACH ROW EXECUTE FUNCTION set_updated_at();
