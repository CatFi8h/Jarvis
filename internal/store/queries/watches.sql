-- Every read joins users for telegram_id: callers address users by chat.

-- name: CreateWatch :one
INSERT INTO watches (user_id, provider, params, target_key, expires_on)
VALUES (@user_id, @provider, @params, @target_key, sqlc.narg(expires_on))
RETURNING *;

-- name: ImportWatch :one
-- Legacy JSON import: keeps the original created/alert timestamps.
INSERT INTO watches (user_id, provider, params, target_key, expires_on,
                     created_at, last_alert_at, warned_not_found)
VALUES (@user_id, @provider, @params, @target_key, sqlc.narg(expires_on),
        @created_at, sqlc.narg(last_alert_at), @warned_not_found)
RETURNING *;

-- name: GetWatch :one
-- Always scoped to the owner: another user's id behaves like a missing one.
SELECT sqlc.embed(w), u.telegram_id
FROM watches w JOIN users u ON u.id = w.user_id
WHERE w.user_id = @user_id AND w.id = @id;

-- name: ListActiveWatchesByUser :many
SELECT sqlc.embed(w), u.telegram_id
FROM watches w JOIN users u ON u.id = w.user_id
WHERE w.user_id = @user_id AND w.provider = @provider AND w.status = 'active'
ORDER BY w.id;

-- name: CountActiveWatchesByUser :one
SELECT count(*) FROM watches
WHERE user_id = @user_id AND provider = @provider AND status = 'active';

-- name: ListActiveWatches :many
SELECT sqlc.embed(w), u.telegram_id
FROM watches w JOIN users u ON u.id = w.user_id
WHERE w.provider = @provider AND w.status = 'active'
ORDER BY w.id;

-- name: FindActiveWatchByParams :one
SELECT sqlc.embed(w), u.telegram_id
FROM watches w JOIN users u ON u.id = w.user_id
WHERE w.user_id = @user_id AND w.provider = @provider AND w.status = 'active'
  AND w.params = @params
ORDER BY w.id
LIMIT 1;

-- name: CancelWatch :one
UPDATE watches SET status = 'cancelled'
WHERE user_id = @user_id AND id = @id AND status = 'active'
RETURNING id;

-- name: CancelAllWatches :execrows
UPDATE watches SET status = 'cancelled'
WHERE user_id = @user_id AND provider = @provider AND status = 'active';

-- name: ExpireWatchesBefore :many
-- Marks active watches dated before @before as expired and returns their ids
-- so owners can be told.
UPDATE watches SET status = 'expired'
WHERE status = 'active' AND expires_on < @before::date
RETURNING id;

-- name: ListWatchesByIDs :many
SELECT sqlc.embed(w), u.telegram_id
FROM watches w JOIN users u ON u.id = w.user_id
WHERE w.id = ANY(@ids::bigint[])
ORDER BY w.id;

-- name: UpdateWatchResult :exec
UPDATE watches
SET last_result = @last_result, last_result_key = sqlc.narg(last_result_key),
    last_result_args = sqlc.narg(last_result_args), available = @available
WHERE id = @id;

-- name: SetWatchLastAlert :exec
UPDATE watches SET last_alert_at = @last_alert_at WHERE id = @id;

-- name: SetWatchWarned :exec
UPDATE watches SET warned_not_found = @warned WHERE id = @id;

-- name: SetWatchMuted :execrows
UPDATE watches SET muted = @muted WHERE user_id = @user_id AND id = @id;

-- name: SetWatchHeartbeatOff :execrows
UPDATE watches SET heartbeat_off = @heartbeat_off WHERE user_id = @user_id AND id = @id;

-- name: ListSchedulableWatches :many
-- Active watches for the scheduler, with effective mute/heartbeat flags: the
-- watch's own flags, plus for gr the owner's chat-level prefs (users.gr_*; an
-- unsubscribed chat gets nothing).
SELECT sqlc.embed(w), u.telegram_id,
       (w.muted OR (w.provider = 'gr' AND (u.gr_muted OR NOT u.gr_subscribed)))::boolean AS effective_muted,
       (w.heartbeat_off OR (w.provider = 'gr' AND (u.gr_heartbeat_off OR NOT u.gr_subscribed)))::boolean AS effective_heartbeat_off
FROM watches w JOIN users u ON u.id = w.user_id
WHERE w.status = 'active'
ORDER BY w.id;

-- name: GetSchedulableWatch :one
SELECT sqlc.embed(w), u.telegram_id,
       (w.muted OR (w.provider = 'gr' AND (u.gr_muted OR NOT u.gr_subscribed)))::boolean AS effective_muted,
       (w.heartbeat_off OR (w.provider = 'gr' AND (u.gr_heartbeat_off OR NOT u.gr_subscribed)))::boolean AS effective_heartbeat_off
FROM watches w JOIN users u ON u.id = w.user_id
WHERE w.id = @id;

-- name: PauseUserWatches :execrows
-- The user blocked the bot: stop polling for them until they come back.
UPDATE watches SET status = 'paused' WHERE user_id = @user_id AND status = 'active';

-- name: ResumeUserWatches :execrows
UPDATE watches SET status = 'active' WHERE user_id = @user_id AND status = 'paused';

-- name: CountAllActiveWatchesByUser :one
-- All providers: quotas count every active watch of the user.
SELECT count(*) FROM watches WHERE user_id = @user_id AND status = 'active';
