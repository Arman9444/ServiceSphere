-- 0006: AI settings, usage, conversations, pending actions, tool-call audit, knowledge base, embeddings.

CREATE TABLE ai_settings (
    key         text PRIMARY KEY,
    value       jsonb       NOT NULL,
    updated_by  uuid REFERENCES users (id),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ai_usage_logs (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id        uuid REFERENCES users (id) ON DELETE SET NULL,
    feature        text        NOT NULL,
    engine         text        NOT NULL CHECK (engine IN ('llm', 'baseline')),
    provider       text        NOT NULL DEFAULT '',
    model          text        NOT NULL DEFAULT '',
    input_tokens   integer     NOT NULL DEFAULT 0,
    output_tokens  integer     NOT NULL DEFAULT 0,
    cost_micros    bigint      NOT NULL DEFAULT 0,   -- USD * 1e6 (estimate)
    latency_ms     integer     NOT NULL DEFAULT 0,
    status         text        NOT NULL CHECK (status IN ('ok', 'error', 'fallback', 'quota_exceeded', 'cached')),
    error_code     text        NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ai_usage_logs_user_idx ON ai_usage_logs (user_id, created_at DESC);
CREATE INDEX ai_usage_logs_created_idx ON ai_usage_logs (created_at);

CREATE TABLE conversations (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title       text        NOT NULL DEFAULT 'New conversation',
    language    text        NOT NULL DEFAULT 'en',
    state       jsonb       NOT NULL DEFAULT '{}',    -- slots remembered across turns (service, date, …)
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX conversations_user_idx ON conversations (user_id, updated_at DESC);
CREATE TRIGGER conversations_updated_at BEFORE UPDATE ON conversations FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE conversation_messages (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id  uuid        NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,
    role             text        NOT NULL CHECK (role IN ('user', 'assistant', 'tool')),
    content          text        NOT NULL DEFAULT '',
    payload          jsonb       NOT NULL DEFAULT '{}',   -- cards, sources, pending action, tool name/args
    engine           text        NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX conversation_messages_conv_idx ON conversation_messages (conversation_id, created_at);

-- Sensitive actions proposed by the assistant wait here until the human confirms (ADR-018).
CREATE TABLE ai_pending_actions (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id          uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    conversation_id  uuid REFERENCES conversations (id) ON DELETE CASCADE,
    action           text        NOT NULL CHECK (action IN ('create_booking', 'cancel_booking')),
    args             jsonb       NOT NULL,
    summary          text        NOT NULL,
    status           text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'confirmed', 'cancelled', 'expired', 'failed')),
    result           jsonb,
    expires_at       timestamptz NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    decided_at       timestamptz
);
CREATE INDEX ai_pending_actions_user_idx ON ai_pending_actions (user_id, status);

CREATE TABLE ai_tool_calls (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    conversation_id  uuid REFERENCES conversations (id) ON DELETE SET NULL,
    user_id          uuid REFERENCES users (id) ON DELETE SET NULL,
    tool             text        NOT NULL,
    args             jsonb       NOT NULL DEFAULT '{}',
    status           text        NOT NULL CHECK (status IN ('ok', 'invalid_args', 'forbidden', 'error', 'timeout')),
    error            text        NOT NULL DEFAULT '',
    duration_ms      integer     NOT NULL DEFAULT 0,
    created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ai_tool_calls_created_idx ON ai_tool_calls (created_at DESC);

CREATE TABLE knowledge_documents (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    title         text        NOT NULL CHECK (char_length(title) BETWEEN 3 AND 200),
    source        text        NOT NULL DEFAULT '',
    visibility    text        NOT NULL DEFAULT 'public' CHECK (visibility IN ('public', 'customer', 'provider', 'admin')),
    content       text        NOT NULL,
    content_hash  bytea       NOT NULL,
    status        text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'indexed', 'failed')),
    chunk_count   integer     NOT NULL DEFAULT 0,
    error         text,
    created_by    uuid REFERENCES users (id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (source)
);
CREATE TRIGGER knowledge_documents_updated_at BEFORE UPDATE ON knowledge_documents FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE document_chunks (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    document_id   uuid        NOT NULL REFERENCES knowledge_documents (id) ON DELETE CASCADE,
    chunk_index   integer     NOT NULL,
    heading       text        NOT NULL DEFAULT '',
    content       text        NOT NULL,
    token_count   integer     NOT NULL,
    visibility    text        NOT NULL,   -- copied from the document so retrieval filters without a join
    tsv           tsvector GENERATED ALWAYS AS (
        setweight(to_tsvector('english', coalesce(heading, '')), 'A') ||
        setweight(to_tsvector('english', coalesce(content, '')), 'B')
    ) STORED,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (document_id, chunk_index)
);
CREATE INDEX document_chunks_tsv_idx ON document_chunks USING gin (tsv);
CREATE INDEX document_chunks_visibility_idx ON document_chunks (visibility);

-- Embeddings for services, knowledge chunks and support tickets.
-- Uses pgvector when the extension is installed (production / Docker / CI),
-- otherwise a real[] column so the app still runs on a plain PostgreSQL (see ADR-013).
DO $$
BEGIN
    BEGIN
        CREATE EXTENSION IF NOT EXISTS vector;
    EXCEPTION WHEN OTHERS THEN
        RAISE NOTICE 'pgvector extension not available (%); falling back to real[] embeddings', SQLERRM;
    END;

    IF EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector') THEN
        EXECUTE $sql$
            CREATE TABLE embeddings (
                entity_type   text        NOT NULL CHECK (entity_type IN ('service', 'chunk', 'ticket')),
                entity_id     uuid        NOT NULL,
                model         text        NOT NULL,
                content_hash  bytea       NOT NULL,
                embedding     vector(768) NOT NULL,
                updated_at    timestamptz NOT NULL DEFAULT now(),
                PRIMARY KEY (entity_type, entity_id)
            )$sql$;
        -- Partial HNSW indexes: one ANN graph per entity type, cosine distance.
        EXECUTE 'CREATE INDEX embeddings_service_hnsw ON embeddings USING hnsw (embedding vector_cosine_ops) WHERE entity_type = ''service''';
        EXECUTE 'CREATE INDEX embeddings_chunk_hnsw ON embeddings USING hnsw (embedding vector_cosine_ops) WHERE entity_type = ''chunk''';
        EXECUTE 'CREATE INDEX embeddings_ticket_hnsw ON embeddings USING hnsw (embedding vector_cosine_ops) WHERE entity_type = ''ticket''';
    ELSE
        EXECUTE $sql$
            CREATE TABLE embeddings (
                entity_type   text        NOT NULL CHECK (entity_type IN ('service', 'chunk', 'ticket')),
                entity_id     uuid        NOT NULL,
                model         text        NOT NULL,
                content_hash  bytea       NOT NULL,
                embedding     real[]      NOT NULL CHECK (array_length(embedding, 1) = 768),
                updated_at    timestamptz NOT NULL DEFAULT now(),
                PRIMARY KEY (entity_type, entity_id)
            )$sql$;
    END IF;
END $$;
