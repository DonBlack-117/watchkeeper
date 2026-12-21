-- +goose Up
-- check_results gets millions of rows and loses a day of them every day: the
-- default 20 % threshold lets dead rows pile up and index-only scans fall back
-- to the heap. Vacuum and analyze after 1 % instead.
ALTER TABLE check_results SET (autovacuum_vacuum_scale_factor = 0.01, autovacuum_analyze_scale_factor = 0.01);

-- incidents_one_open only covers open incidents; this serves the per-check
-- history and the cascade when a check is deleted.
CREATE INDEX incidents_check_started ON incidents (check_id, started_at DESC);

-- +goose Down
DROP INDEX incidents_check_started;
ALTER TABLE check_results RESET (autovacuum_vacuum_scale_factor, autovacuum_analyze_scale_factor);
