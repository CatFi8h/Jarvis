-- name: InsertAudit :exec
INSERT INTO audit_log (actor_user_id, action, entity, data)
VALUES (sqlc.narg(actor_user_id), @action, @entity, @data);

-- name: ListAudit :many
SELECT * FROM audit_log ORDER BY id DESC LIMIT @lim;

-- name: ListAuditPage :many
SELECT * FROM audit_log
WHERE (sqlc.narg(before_id)::bigint IS NULL OR id < sqlc.narg(before_id))
ORDER BY id DESC
LIMIT @lim;

-- name: AdminAuditPage :many
-- Audit entries with the actor's name; filter by actor and action prefix.
SELECT a.*, u.telegram_id AS actor_telegram_id, u.username AS actor_username, u.first_name AS actor_first_name
FROM audit_log a LEFT JOIN users u ON u.id = a.actor_user_id
WHERE (sqlc.narg(actor)::bigint IS NULL OR a.actor_user_id = sqlc.narg(actor))
  AND (@action::text = '' OR a.action LIKE @action || '%')
  AND (sqlc.narg(before_id)::bigint IS NULL OR a.id < sqlc.narg(before_id))
ORDER BY a.id DESC
LIMIT @lim;

-- name: SettingsLastChanges :many
-- Who changed each setting last (entity = 'setting:<key>').
SELECT DISTINCT ON (a.entity) a.entity, a.at, a.actor_user_id, u.username AS actor_username, u.first_name AS actor_first_name
FROM audit_log a LEFT JOIN users u ON u.id = a.actor_user_id
WHERE a.action = 'settings.update'
ORDER BY a.entity, a.id DESC;
