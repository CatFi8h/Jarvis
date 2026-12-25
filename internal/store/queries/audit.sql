-- name: InsertAudit :exec
INSERT INTO audit_log (actor_user_id, action, entity, data)
VALUES (sqlc.narg(actor_user_id), @action, @entity, @data);

-- name: ListAudit :many
SELECT * FROM audit_log ORDER BY id DESC LIMIT @lim;
