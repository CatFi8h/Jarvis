-- name: GetSetting :one
SELECT * FROM app_settings WHERE key = @key;

-- name: ListSettings :many
SELECT * FROM app_settings ORDER BY key;

-- name: SetSetting :one
INSERT INTO app_settings (key, value)
VALUES (@key, @value)
ON CONFLICT (key) DO UPDATE
SET value = EXCLUDED.value, updated_at = now()
RETURNING *;
