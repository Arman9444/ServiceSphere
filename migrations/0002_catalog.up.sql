-- 0002: categories, services, images, availability, favourites.

CREATE TABLE service_categories (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    parent_id    uuid REFERENCES service_categories (id) ON DELETE RESTRICT,
    slug         text        NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    name         text        NOT NULL CHECK (char_length(name) BETWEEN 2 AND 80),
    name_bn      text        NOT NULL DEFAULT '',
    description  text        NOT NULL DEFAULT '',
    icon         text        NOT NULL DEFAULT 'wrench',
    keywords     text[]      NOT NULL DEFAULT '{}',
    sort_order   integer     NOT NULL DEFAULT 0,
    is_active    boolean     NOT NULL DEFAULT true,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX service_categories_parent_idx ON service_categories (parent_id);
CREATE TRIGGER service_categories_updated_at BEFORE UPDATE ON service_categories FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE services (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_id       uuid        NOT NULL REFERENCES provider_profiles (id) ON DELETE CASCADE,
    category_id       uuid        NOT NULL REFERENCES service_categories (id),
    title             text        NOT NULL CHECK (char_length(title) BETWEEN 3 AND 140),
    slug              text        NOT NULL UNIQUE,
    description       text        NOT NULL DEFAULT '' CHECK (char_length(description) <= 5000),
    price_cents       bigint      NOT NULL CHECK (price_cents >= 0),
    price_type        text        NOT NULL DEFAULT 'fixed' CHECK (price_type IN ('fixed', 'starting_at', 'hourly')),
    currency          char(3)     NOT NULL DEFAULT 'BDT',
    duration_minutes  integer     NOT NULL CHECK (duration_minutes BETWEEN 15 AND 720),
    location_type     text        NOT NULL DEFAULT 'on_site' CHECK (location_type IN ('on_site', 'in_store', 'remote')),
    city              text        NOT NULL DEFAULT '',
    tags              text[]      NOT NULL DEFAULT '{}',
    status            text        NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'active', 'paused', 'suspended')),
    moderation_note   text,
    seo_title         text        NOT NULL DEFAULT '',
    seo_description   text        NOT NULL DEFAULT '',
    rating_avg        numeric(3, 2) NOT NULL DEFAULT 0,
    rating_count      integer     NOT NULL DEFAULT 0,
    booking_count     integer     NOT NULL DEFAULT 0,
    -- Weighted full-text document: title (A) > tags (B) > description (C).
    search_tsv        tsvector GENERATED ALWAYS AS (
        setweight(to_tsvector('english', coalesce(title, '')), 'A') ||
        setweight(to_tsvector('english', ss_text_array_to_string(tags)), 'B') ||
        setweight(to_tsvector('english', coalesce(description, '')), 'C')
    ) STORED,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    -- Soft delete: bookings, reviews and payments keep referencing historical services.
    deleted_at        timestamptz
);
CREATE INDEX services_search_tsv_idx ON services USING gin (search_tsv);
CREATE INDEX services_title_trgm_idx ON services USING gin (title gin_trgm_ops);
CREATE INDEX services_live_category_idx ON services (category_id, price_cents) WHERE status = 'active' AND deleted_at IS NULL;
CREATE INDEX services_provider_idx ON services (provider_id) WHERE deleted_at IS NULL;
CREATE INDEX services_city_idx ON services (lower(city)) WHERE status = 'active' AND deleted_at IS NULL;
CREATE TRIGGER services_updated_at BEFORE UPDATE ON services FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE service_images (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    service_id   uuid        NOT NULL REFERENCES services (id) ON DELETE CASCADE,
    file_key     text        NOT NULL,
    url          text        NOT NULL,
    alt_text     text        NOT NULL DEFAULT '',
    sort_order   integer     NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX service_images_service_idx ON service_images (service_id, sort_order);

-- Weekly working hours, interpreted in the provider's timezone. weekday: 0 = Sunday … 6 = Saturday.
CREATE TABLE provider_availability (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_id  uuid        NOT NULL REFERENCES provider_profiles (id) ON DELETE CASCADE,
    weekday      smallint    NOT NULL CHECK (weekday BETWEEN 0 AND 6),
    start_time   time        NOT NULL,
    end_time     time        NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CHECK (end_time > start_time)
);
CREATE INDEX provider_availability_provider_idx ON provider_availability (provider_id, weekday);

-- Date-specific overrides: a day off, or different hours for that date.
CREATE TABLE availability_exceptions (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_id  uuid        NOT NULL REFERENCES provider_profiles (id) ON DELETE CASCADE,
    date         date        NOT NULL,
    kind         text        NOT NULL CHECK (kind IN ('unavailable', 'custom_hours')),
    start_time   time,
    end_time     time,
    reason       text        NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (provider_id, date),
    CHECK (
        (kind = 'unavailable' AND start_time IS NULL AND end_time IS NULL)
        OR (kind = 'custom_hours' AND start_time IS NOT NULL AND end_time IS NOT NULL AND end_time > start_time)
    )
);

CREATE TABLE favorite_providers (
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider_id  uuid        NOT NULL REFERENCES provider_profiles (id) ON DELETE CASCADE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, provider_id)
);

CREATE TABLE favorite_services (
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    service_id   uuid        NOT NULL REFERENCES services (id) ON DELETE CASCADE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, service_id)
);
CREATE INDEX favorite_services_service_idx ON favorite_services (service_id);
