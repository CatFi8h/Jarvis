-- name: InsertNotification :one
INSERT INTO notifications (user_id, watch_id, kind, payload)
VALUES (@user_id, sqlc.narg(watch_id), @kind, @payload)
RETURNING id;

-- name: ListPendingNotifications :many
SELECT n.id, n.user_id, n.watch_id, n.kind, n.payload, n.attempts, u.telegram_id
FROM notifications n JOIN users u ON u.id = n.user_id
WHERE n.status = 'pending'
ORDER BY n.id
LIMIT @lim;

-- name: MarkNotificationSent :exec
UPDATE notifications SET status = 'sent', sent_at = now(), attempts = attempts + 1 WHERE id = @id;

-- name: MarkNotificationAttempt :exec
-- A failed send: count it, and give up (status failed) after @max_attempts.
UPDATE notifications
SET attempts = attempts + 1,
    status = CASE WHEN attempts + 1 >= @max_attempts::int THEN 'failed' ELSE 'pending' END
WHERE id = @id;
