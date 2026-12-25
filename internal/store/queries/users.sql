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
