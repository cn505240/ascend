-- name: InsertDelegation :exec
INSERT INTO delegations (id, delegator_id, delegate_id, starts_at, ends_at, created_at)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: GetDelegation :one
SELECT * FROM delegations WHERE id = $1;

-- name: RevokeDelegation :exec
UPDATE delegations SET revoked_at = $2 WHERE id = $1;

-- name: ActiveDelegationExists :one
SELECT EXISTS (
    SELECT 1 FROM delegations
    WHERE delegator_id = @delegator_id AND delegate_id = @delegate_id
      AND revoked_at IS NULL AND starts_at <= @now AND ends_at > @now
);

-- name: ListDelegations :many
SELECT * FROM delegations
WHERE (sqlc.narg(delegator_id)::uuid IS NULL OR delegator_id = sqlc.narg(delegator_id))
  AND (sqlc.narg(delegate_id)::uuid IS NULL OR delegate_id = sqlc.narg(delegate_id))
  AND (sqlc.narg(cursor_time)::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg(cursor_time)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT $1;
