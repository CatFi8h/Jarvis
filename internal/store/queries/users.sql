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

-- name: MarkActiveDay :exec
-- Record that a user was active on a day (Asia/Tbilisi date), for DAU.
INSERT INTO user_activity_days (day, user_id) VALUES (@day, @user_id) ON CONFLICT DO NOTHING;

-- name: AdminKPIs :one
-- Dashboard KPIs with the value a week earlier. Days are Asia/Tbilisi dates;
-- DAU is the last complete day vs the same weekday a week before; alerts today
-- vs the same span a week ago. The caller passes the Tbilisi day bounds.
SELECT
  (SELECT count(*) FROM users u1)::int AS users_total,
  (SELECT count(*) FROM users u2 WHERE u2.created_at < now() - interval '7 days')::int AS users_total_prev,
  (SELECT count(*) FROM users u3 WHERE u3.created_at >= now() - interval '7 days')::int AS new_7d,
  (SELECT count(*) FROM users u4 WHERE u4.created_at >= now() - interval '14 days'
                                   AND u4.created_at <  now() - interval '7 days')::int AS new_7d_prev,
  (SELECT count(*) FROM user_activity_days d1 WHERE d1.day = @day::date)::int AS dau,
  (SELECT count(*) FROM user_activity_days d2 WHERE d2.day = @day_prev::date)::int AS dau_prev,
  (SELECT count(*) FROM watches w1 WHERE w1.status = 'active')::int AS active_watches,
  (SELECT count(*) FROM notifications n1 WHERE n1.kind = 'alert' AND n1.created_at >= @today_start::timestamptz)::int AS alerts_today,
  (SELECT count(*) FROM notifications n2 WHERE n2.kind = 'alert'
     AND n2.created_at >= @prev_start::timestamptz
     AND n2.created_at <  @prev_end::timestamptz)::int AS alerts_today_prev;

-- name: BroadcastRecipients :one
-- Users a broadcast would reach: not banned, not blocked the bot, lang filter ('' = all).
SELECT count(*)::int FROM users
WHERE banned_at IS NULL AND blocked_bot_at IS NULL AND (@lang::text = '' OR lang = @lang);

-- name: InsertBroadcast :execrows
INSERT INTO notifications (user_id, kind, payload)
SELECT id, 'system', @payload FROM users
WHERE banned_at IS NULL AND blocked_bot_at IS NULL AND (@lang::text = '' OR lang = @lang);
