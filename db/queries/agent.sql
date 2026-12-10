-- name: InsertConversation :exec
INSERT INTO agent_conversations (id, user_id, created_at, updated_at) VALUES ($1, $2, $3, $3);

-- name: GetConversation :one
SELECT * FROM agent_conversations WHERE id = $1;

-- name: TouchConversation :exec
UPDATE agent_conversations SET updated_at = $2 WHERE id = $1;

-- name: ListMessages :many
SELECT * FROM agent_messages WHERE conversation_id = $1 ORDER BY seq;

-- name: NextMessageSeq :one
SELECT COALESCE(max(seq), -1)::int + 1 FROM agent_messages WHERE conversation_id = $1;

-- name: InsertMessage :exec
INSERT INTO agent_messages (id, conversation_id, seq, role, content, created_at) VALUES ($1, $2, $3, $4, $5, $6);

-- name: InsertPendingAction :exec
INSERT INTO agent_pending_actions (id, conversation_id, user_id, tool, args, preview, status, expires_at, created_at)
VALUES ($1, $2, $3, $4, $5, $6, 'pending', $7, $8);

-- name: LockPendingAction :one
SELECT * FROM agent_pending_actions WHERE id = $1 FOR UPDATE;

-- name: GetOpenPendingAction :one
SELECT * FROM agent_pending_actions WHERE conversation_id = $1 AND status = 'pending';

-- name: ResolvePendingAction :exec
UPDATE agent_pending_actions SET status = $2, result = $3, resolved_at = $4 WHERE id = $1;

-- name: CancelOpenPendingActions :many
UPDATE agent_pending_actions SET status = 'cancelled', resolved_at = $2
WHERE conversation_id = $1 AND status = 'pending'
RETURNING id;

-- name: InsertAgentStep :exec
INSERT INTO agent_steps (id, conversation_id, user_id, turn_id, seq, kind, name, input, output, error, attempt,
    duration_ms, input_tokens, output_tokens, cache_read_tokens, stop_reason, thinking_summary, trace_id, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19);

-- name: ListAgentSteps :many
SELECT * FROM agent_steps WHERE conversation_id = $1 ORDER BY created_at, seq;

-- name: CountTurnsSince :one
SELECT count(DISTINCT turn_id)::int FROM agent_steps WHERE user_id = $1 AND created_at >= $2;

-- name: LockConversation :one
SELECT * FROM agent_conversations WHERE id = $1 FOR UPDATE;

-- name: CancelPendingAction :many
UPDATE agent_pending_actions SET status = 'cancelled', resolved_at = $2
WHERE id = $1 AND status = 'pending'
RETURNING id;
