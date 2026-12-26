-- 0006_poll_lookup: "last checked" per target for the watch list and charts.

-- +goose Up
CREATE INDEX poll_runs_target_started_idx ON poll_runs (provider, target_key, started_at DESC);

-- +goose Down
DROP INDEX poll_runs_target_started_idx;
