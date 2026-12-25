-- 0004_outbox_i18n: what the T05 outbox sender and the translated bot need.
--
-- watches.last_result_key/args: the latest result as an i18n message (key +
-- named args) so lists render in each user's language; last_result keeps the
-- English text for admin/logs.
-- notifications.next_attempt_at: retry scheduling (Telegram 429 retry_after,
-- backoff after 5xx/network errors). The sender only claims due rows.

-- +goose Up
ALTER TABLE watches
    ADD COLUMN last_result_key  text,
    ADD COLUMN last_result_args jsonb;

ALTER TABLE notifications
    ADD COLUMN next_attempt_at timestamptz NOT NULL DEFAULT now();

DROP INDEX notifications_status_id_idx;
CREATE INDEX notifications_pending_idx ON notifications (next_attempt_at, id) WHERE status = 'pending';

-- +goose Down
DROP INDEX notifications_pending_idx;
CREATE INDEX notifications_status_id_idx ON notifications (status, id);
ALTER TABLE notifications DROP COLUMN next_attempt_at;
ALTER TABLE watches
    DROP COLUMN last_result_args,
    DROP COLUMN last_result_key;
