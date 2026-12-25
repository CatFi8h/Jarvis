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
