-- name: UpsertUser :one
-- Creates the user on first contact (/start, Mini App open, web login) or
-- refreshes their Telegram profile fields and last_seen_at.
INSERT INTO users (telegram_id, username, first_name, lang)
VALUES (@telegram_id, @username, @first_name, @lang)
ON CONFLICT (telegram_id) DO UPDATE
SET username     = EXCLUDED.username,
    first_name   = EXCLUDED.first_name,
    last_seen_at = now()
RETURNING *;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = @id;

-- name: GetUserByTelegramID :one
SELECT * FROM users WHERE telegram_id = @telegram_id;

-- name: SetUserLang :exec
UPDATE users SET lang = @lang WHERE id = @id;

-- name: EnsureUser :one
-- Returns the user for a Telegram id, creating a bare row if it's new (e.g. a
-- Mini App user who never sent a command). Never overwrites profile fields.
INSERT INTO users (telegram_id)
VALUES (@telegram_id)
ON CONFLICT (telegram_id) DO UPDATE SET telegram_id = EXCLUDED.telegram_id
RETURNING *;

-- name: TouchLastSeen :exec
UPDATE users SET last_seen_at = now() WHERE id = @id;

-- name: MarkBlockedBot :exec
UPDATE users SET blocked_bot_at = now() WHERE id = @id;

-- name: SetGRSubscribed :exec
-- Opt in to GR and unmute (what /gr_start and creating a search did).
UPDATE users SET gr_subscribed = true, gr_muted = false WHERE id = @id;

-- name: SetGRMuted :exec
UPDATE users SET gr_muted = @muted WHERE id = @id;

-- name: SetGRHeartbeatOff :exec
UPDATE users SET gr_heartbeat_off = @heartbeat_off WHERE id = @id;

-- name: ListGRTargets :many
-- Telegram ids that should receive a GR broadcast: subscribed and, for alerts,
-- not muted; for heartbeats, not silenced.
SELECT telegram_id FROM users
WHERE gr_subscribed
  AND CASE WHEN @want_alert::boolean THEN NOT gr_muted ELSE NOT gr_heartbeat_off END
ORDER BY telegram_id;

-- name: ImportUser :one
-- Legacy JSON import: insert only if the Telegram id is new (no row = skipped).
INSERT INTO users (telegram_id, gr_subscribed, gr_muted, gr_heartbeat_off)
VALUES (@telegram_id, @gr_subscribed, @gr_muted, @gr_heartbeat_off)
ON CONFLICT (telegram_id) DO NOTHING
RETURNING *;

-- name: ClearBlockedBot :exec
UPDATE users SET blocked_bot_at = NULL WHERE id = @id;

-- name: SetUserRole :exec
UPDATE users SET role = @role WHERE id = @id;

-- name: BanUser :exec
UPDATE users SET banned_at = now() WHERE id = @id;

-- name: UnbanUser :exec
UPDATE users SET banned_at = NULL WHERE id = @id;

-- name: SetUserPlan :exec
UPDATE users SET plan = @plan WHERE id = @id;

-- name: AdminListUsers :many
-- Search by username / first name (substring) or exact Telegram id.
SELECT u.*, (SELECT count(*) FROM watches w WHERE w.user_id = u.id AND w.status = 'active')::int AS active_watches
FROM users u
WHERE (@q::text = '' OR u.username ILIKE '%' || @q || '%' OR u.first_name ILIKE '%' || @q || '%'
       OR u.telegram_id::text = @q)
  AND (sqlc.narg(before_id)::bigint IS NULL OR u.id < sqlc.narg(before_id))
ORDER BY u.id DESC
LIMIT @lim;

-- name: UserCounts :one
SELECT count(*)::int AS total,
       (count(*) FILTER (WHERE created_at >= now() - interval '7 days'))::int AS new_7d,
       (count(*) FILTER (WHERE last_seen_at >= now() - interval '1 day'))::int AS dau
FROM users;
