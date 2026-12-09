-- name: InsertAuditEvent :exec
INSERT INTO audit_events (occurred_at, actor_id, on_behalf_of_id, source, conversation_id, action,
    entity_type, entity_id, request_id, before, after, trace_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12);

-- name: ListAuditByRequest :many
SELECT * FROM audit_events
WHERE request_id = $1 AND (sqlc.narg(after_id)::bigint IS NULL OR id > sqlc.narg(after_id))
ORDER BY id
LIMIT $2;

-- name: ListAuditByEntity :many
SELECT * FROM audit_events WHERE entity_type = $1 AND entity_id = $2 ORDER BY id;
