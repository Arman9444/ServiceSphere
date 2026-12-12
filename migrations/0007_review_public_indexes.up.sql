-- 0007: the public review queries show 'published' and 'flagged' reviews
-- (a flagged review stays visible until a moderator decides, so that a few
-- reports cannot hide a negative review). The partial indexes from 0004 only
-- covered 'published', so the planner could not use them for those queries.
DROP INDEX IF EXISTS reviews_provider_idx;
DROP INDEX IF EXISTS reviews_service_idx;
CREATE INDEX reviews_provider_idx ON reviews (provider_id, created_at DESC) WHERE status IN ('published', 'flagged');
CREATE INDEX reviews_service_idx ON reviews (service_id, created_at DESC) WHERE status IN ('published', 'flagged');
