-- name: InsertTemplate :exec
INSERT INTO workflow_templates (id, key, name, description, active, created_by, created_at)
VALUES ($1, $2, $3, $4, true, $5, $6);

-- name: GetTemplate :one
SELECT * FROM workflow_templates WHERE id = $1;

-- name: GetTemplateForUpdate :one
SELECT * FROM workflow_templates WHERE id = $1 FOR UPDATE;

-- name: TemplateKeyExists :one
SELECT EXISTS (SELECT 1 FROM workflow_templates WHERE key = $1);

-- name: ListTemplates :many
SELECT * FROM workflow_templates
WHERE (sqlc.narg(active)::boolean IS NULL OR active = sqlc.narg(active))
  AND (sqlc.narg(cursor_time)::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg(cursor_time)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT $1;

-- name: SetTemplateActive :exec
UPDATE workflow_templates SET active = $2 WHERE id = $1;

-- name: InsertTemplateVersion :exec
INSERT INTO workflow_template_versions (id, template_id, version, currency, fields, created_by, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: SupersedeCurrentVersion :exec
UPDATE workflow_template_versions SET superseded_at = $2
WHERE template_id = $1 AND superseded_at IS NULL;

-- name: GetCurrentVersion :one
SELECT * FROM workflow_template_versions WHERE template_id = $1 AND superseded_at IS NULL;

-- name: GetVersion :one
SELECT * FROM workflow_template_versions WHERE id = $1;

-- name: GetVersionByNumber :one
SELECT * FROM workflow_template_versions WHERE template_id = $1 AND version = $2;

-- name: ListVersions :many
SELECT * FROM workflow_template_versions WHERE template_id = $1 ORDER BY version DESC;

-- name: InsertTemplateStage :exec
INSERT INTO template_stages (id, version_id, position, name, condition) VALUES ($1, $2, $3, $4, $5);

-- name: InsertTemplateStep :exec
INSERT INTO template_steps (id, stage_id, position, name, approver_type, approver_user_id, approver_group_id,
    approval_rule, approval_count, escalate_after_minutes, escalate_to_type, escalate_to_user_id, escalate_to_group_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13);

-- name: ListTemplateStages :many
SELECT * FROM template_stages WHERE version_id = $1 ORDER BY position;

-- name: ListTemplateSteps :many
SELECT st.* FROM template_steps st
JOIN template_stages sg ON sg.id = st.stage_id
WHERE sg.version_id = $1
ORDER BY sg.position, st.position;
