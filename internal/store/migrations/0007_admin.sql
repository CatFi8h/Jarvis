-- +goose Up
-- One row per user per active day (Asia/Tbilisi date) so the admin dashboard
-- can compare DAU week over week; users.last_seen_at alone has no history.
CREATE TABLE user_activity_days (
    day     date   NOT NULL,
    user_id bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    PRIMARY KEY (day, user_id)
);
CREATE INDEX user_activity_days_user_idx ON user_activity_days (user_id);

-- Admin filters: notifications per user, audit by actor, watches by date.
CREATE INDEX notifications_user_id_idx ON notifications (user_id, id);
CREATE INDEX notifications_kind_created_idx ON notifications (kind, created_at);
CREATE INDEX audit_log_actor_idx ON audit_log (actor_user_id, id);
CREATE INDEX poll_runs_failed_idx ON poll_runs (started_at) WHERE NOT ok;

-- +goose Down
DROP INDEX poll_runs_failed_idx;
DROP INDEX audit_log_actor_idx;
DROP INDEX notifications_kind_created_idx;
DROP INDEX notifications_user_id_idx;
DROP TABLE user_activity_days;
