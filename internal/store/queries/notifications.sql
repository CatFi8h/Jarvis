-- name: InsertNotification :one
INSERT INTO notifications (user_id, watch_id, kind, payload)
VALUES (@user_id, sqlc.narg(watch_id), @kind, @payload)
RETURNING id;

-- name: ClaimDueNotifications :many
-- Locks up to @lim due pending rows for this transaction; concurrent senders
-- skip them (SKIP LOCKED) instead of waiting.
SELECT n.id, n.user_id, n.watch_id, n.kind, n.payload, n.attempts, u.telegram_id, u.lang
FROM notifications n JOIN users u ON u.id = n.user_id
WHERE n.status = 'pending' AND n.next_attempt_at <= now()
ORDER BY n.id
LIMIT @lim
FOR UPDATE OF n SKIP LOCKED;

-- name: MarkNotificationSent :exec
UPDATE notifications SET status = 'sent', sent_at = now(), attempts = attempts + 1 WHERE id = @id;

-- name: RetryNotification :exec
-- A failed attempt: count it and retry at @next_attempt_at, or give up
-- (failed) after @max_attempts.
UPDATE notifications
SET attempts = attempts + 1,
    next_attempt_at = @next_attempt_at,
    status = CASE WHEN attempts + 1 >= @max_attempts::int THEN 'failed' ELSE 'pending' END
WHERE id = @id;

-- name: DeferNotification :exec
-- Not attempted (rate limit): try again at @next_attempt_at, attempts unchanged.
UPDATE notifications SET next_attempt_at = @next_attempt_at WHERE id = @id;

-- name: FailNotification :exec
UPDATE notifications SET status = 'failed', attempts = attempts + 1 WHERE id = @id;

-- name: FailUserPendingNotifications :execrows
UPDATE notifications SET status = 'failed' WHERE user_id = @user_id AND status = 'pending';

-- name: CountNotificationsByStatus :one
SELECT count(*) FROM notifications WHERE status = @status;

-- name: ListUserNotifications :many
SELECT * FROM notifications
WHERE user_id = @user_id
  AND (sqlc.narg(before_id)::bigint IS NULL OR id < sqlc.narg(before_id))
ORDER BY id DESC
LIMIT @lim;

-- name: AlertsPerDay :many
-- Alerts queued per day (UTC) since @since.
SELECT date_trunc('day', created_at)::timestamptz AS day, count(*)::int AS n
FROM notifications
WHERE kind = 'alert' AND created_at >= @since
GROUP BY 1 ORDER BY 1;

-- name: AlertTimes :many
-- When alerts were queued for a watch (chart event markers).
SELECT created_at FROM notifications
WHERE watch_id = @watch_id AND kind = 'alert' AND created_at >= @from_ts AND created_at < @to_ts
ORDER BY created_at;
