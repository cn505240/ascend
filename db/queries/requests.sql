-- name: InsertRequest :exec
INSERT INTO requests (id, template_version_id, requester_id, title, fields, state, supersedes_request_id,
    current_stage_position, created_at, updated_at, completed_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9, $10);

-- name: GetRequest :one
SELECT * FROM requests WHERE id = $1;

-- name: LockRequest :one
SELECT * FROM requests WHERE id = $1 FOR UPDATE;

-- name: UpdateRequestState :exec
UPDATE requests SET state = $2, current_stage_position = $3, updated_at = $4, completed_at = $5
WHERE id = $1;

-- name: ListRequests :many
SELECT * FROM requests
WHERE (sqlc.narg(requester_id)::uuid IS NULL OR requester_id = sqlc.narg(requester_id))
  AND (sqlc.narg(state)::text IS NULL OR state = sqlc.narg(state))
  AND (sqlc.narg(cursor_time)::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg(cursor_time)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT $1;

-- name: InsertRequestStage :exec
INSERT INTO request_stages (id, request_id, template_stage_id, position, name, state, skip_reason, activated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: ListRequestStages :many
SELECT * FROM request_stages WHERE request_id = $1 ORDER BY position;

-- name: UpdateRequestStage :exec
UPDATE request_stages SET state = $2, activated_at = COALESCE($3, activated_at), completed_at = $4
WHERE id = $1;

-- name: CancelPlannedStages :exec
UPDATE request_stages SET state = 'cancelled', completed_at = $2
WHERE request_id = $1 AND state = 'planned';

-- name: InsertRequestStep :exec
INSERT INTO request_steps (id, request_stage_id, template_step_id, position, name, required_approvals, state, due_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: ListRequestSteps :many
SELECT rs.* FROM request_steps rs
JOIN request_stages sg ON sg.id = rs.request_stage_id
WHERE sg.request_id = $1
ORDER BY sg.position, rs.position;

-- name: UpdateRequestStep :exec
UPDATE request_steps SET state = $2, required_approvals = $3, due_at = $4 WHERE id = $1;

-- name: CancelUnfinishedSteps :exec
UPDATE request_steps rs SET state = 'cancelled'
FROM request_stages sg
WHERE sg.id = rs.request_stage_id AND sg.request_id = $1 AND rs.state IN ('pending', 'active');

-- name: InsertTask :exec
INSERT INTO tasks (id, request_id, request_step_id, assignee_id, state, created_at)
VALUES ($1, $2, $3, $4, 'open', $5);

-- name: GetTask :one
SELECT * FROM tasks WHERE id = $1;

-- name: ListTasksByRequest :many
SELECT * FROM tasks WHERE request_id = $1 ORDER BY created_at, id;

-- name: CloseTask :exec
UPDATE tasks SET state = $2, closed_at = $3 WHERE id = $1;

-- name: CancelOpenTasksForStep :many
UPDATE tasks SET state = 'cancelled', cancel_reason = $2, closed_at = $3
WHERE request_step_id = $1 AND state = 'open'
RETURNING id;

-- name: CancelOpenTasksForRequest :many
UPDATE tasks SET state = 'cancelled', cancel_reason = $2, closed_at = $3
WHERE request_id = $1 AND state = 'open'
RETURNING id;

-- name: InsertDecision :exec
INSERT INTO decisions (id, task_id, request_id, request_stage_id, actor_id, on_behalf_of_id, outcome, comment, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- name: ListDecisionsByRequest :many
SELECT * FROM decisions WHERE request_id = $1 ORDER BY created_at, id;

-- name: HasDecidedInStage :one
SELECT EXISTS (SELECT 1 FROM decisions WHERE request_stage_id = $1 AND actor_id = $2);

-- name: TallyStep :one
SELECT
    count(*) FILTER (WHERE d.outcome = 'approve')::int         AS approvals,
    count(*) FILTER (WHERE d.outcome = 'reject')::int          AS rejections,
    count(*) FILTER (WHERE d.outcome = 'request_changes')::int AS change_requests
FROM decisions d
JOIN tasks t ON t.id = d.task_id
WHERE t.request_step_id = $1;

-- name: IsInvolved :one
-- Whether the user holds, or is currently delegated by someone who holds, a task on the request.
SELECT EXISTS (
    SELECT 1 FROM tasks t
    WHERE t.request_id = @request_id
      AND (t.assignee_id = @user_id OR t.assignee_id IN (
          SELECT delegator_id FROM delegations
          WHERE delegate_id = @user_id AND revoked_at IS NULL AND starts_at <= @now AND ends_at > @now))
);

-- name: ListActionableTasks :many
-- The inbox: open tasks the user can act on now, directly or as an active delegate, excluding
-- their own requests and stages where they have already decided.
SELECT t.id, t.request_id, t.request_step_id, t.assignee_id, t.created_at,
       rs.name AS step_name, rs.due_at, sg.id AS stage_id, sg.name AS stage_name,
       r.title, r.requester_id, r.fields, r.template_version_id
FROM tasks t
JOIN request_steps rs ON rs.id = t.request_step_id
JOIN request_stages sg ON sg.id = rs.request_stage_id
JOIN requests r ON r.id = t.request_id
WHERE t.state = 'open'
  AND r.requester_id <> @user_id
  AND (t.assignee_id = @user_id OR t.assignee_id IN (
      SELECT delegator_id FROM delegations
      WHERE delegate_id = @user_id AND revoked_at IS NULL AND starts_at <= @now AND ends_at > @now))
  AND NOT EXISTS (SELECT 1 FROM decisions d WHERE d.request_stage_id = sg.id AND d.actor_id = @user_id)
  AND (sqlc.narg(cursor_time)::timestamptz IS NULL
       OR (t.created_at, t.id) < (sqlc.narg(cursor_time)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY t.created_at DESC, t.id DESC
LIMIT @lim;
