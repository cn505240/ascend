package migrations_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/cn505240/ascend/internal/testutil/pgtest"
)

func TestAuditEventsAreAppendOnly(t *testing.T) {
	t.Parallel()
	db := pgtest.New(t)
	ctx := t.Context()

	_, err := db.Exec(ctx, `INSERT INTO audit_events (occurred_at, source, action, entity_type, entity_id)
		VALUES (now(), 'api', 'test.created', 'test', $1)`, uuid.New())
	require.NoError(t, err)

	_, err = db.Exec(ctx, `UPDATE audit_events SET action = 'tampered'`)
	require.ErrorContains(t, err, "append-only")

	_, err = db.Exec(ctx, `DELETE FROM audit_events`)
	require.ErrorContains(t, err, "append-only")
}

func TestOneDecisionPerPersonPerStage(t *testing.T) {
	t.Parallel()
	db := pgtest.New(t)
	ctx := t.Context()

	// Minimal fixture: one user approving two tasks in the same stage.
	user, tmpl, ver, stage, step, req, rstage, rstep := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	other := uuid.New()
	group := uuid.New()
	mustExec := func(sql string, args ...any) {
		t.Helper()
		_, err := db.Exec(ctx, sql, args...)
		require.NoError(t, err)
	}
	mustExec(`INSERT INTO users (id, email, display_name, role) VALUES ($1, 'a@x', 'A', 'member'), ($2, 'b@x', 'B', 'member')`, user, other)
	mustExec(`INSERT INTO groups (id, name) VALUES ($1, 'G')`, group)
	mustExec(`INSERT INTO workflow_templates (id, key, name, created_by) VALUES ($1, 'k', 'K', $2)`, tmpl, user)
	mustExec(`INSERT INTO workflow_template_versions (id, template_id, version, currency, fields, created_by) VALUES ($1, $2, 1, 'USD', '[]', $3)`, ver, tmpl, user)
	mustExec(`INSERT INTO template_stages (id, version_id, position, name) VALUES ($1, $2, 0, 's')`, stage, ver)
	mustExec(`INSERT INTO template_steps (id, stage_id, position, name, approver_type, approver_group_id, approval_rule, approval_count)
		VALUES ($1, $2, 0, 'st', 'group', $3, 'count', 2)`, step, stage, group)
	mustExec(`INSERT INTO requests (id, template_version_id, requester_id, title, fields, state, created_at, updated_at)
		VALUES ($1, $2, $3, 't', '{}', 'pending', now(), now())`, req, ver, other)
	mustExec(`INSERT INTO request_stages (id, request_id, template_stage_id, position, name, state) VALUES ($1, $2, $3, 0, 's', 'active')`, rstage, req, stage)
	mustExec(`INSERT INTO request_steps (id, request_stage_id, template_step_id, position, name, required_approvals, state)
		VALUES ($1, $2, $3, 0, 'st', 2, 'active')`, rstep, rstage, step)

	task1, task2 := uuid.New(), uuid.New()
	mustExec(`INSERT INTO tasks (id, request_id, request_step_id, assignee_id, state, created_at) VALUES ($1, $2, $3, $4, 'open', now())`, task1, req, rstep, user)
	third := uuid.New()
	mustExec(`INSERT INTO users (id, email, display_name, role) VALUES ($1, 'c@x', 'C', 'member')`, third)
	mustExec(`INSERT INTO tasks (id, request_id, request_step_id, assignee_id, state, created_at) VALUES ($1, $2, $3, $4, 'open', now())`, task2, req, rstep, third)

	mustExec(`INSERT INTO decisions (id, task_id, request_id, request_stage_id, actor_id, outcome, created_at)
		VALUES ($1, $2, $3, $4, $5, 'approve', now())`, uuid.New(), task1, req, rstage, user)

	// The same person acting again in the stage, here on behalf of someone else, is refused.
	_, err := db.Exec(ctx, `INSERT INTO decisions (id, task_id, request_id, request_stage_id, actor_id, on_behalf_of_id, outcome, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'approve', now())`, uuid.New(), task2, req, rstage, user, third)
	require.ErrorContains(t, err, "decisions_request_stage_id_actor_id_key")
}

func TestTemplateStepConstraints(t *testing.T) {
	t.Parallel()
	db := pgtest.New(t)
	ctx := t.Context()

	user, tmpl, ver, stage := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO users (id, email, display_name, role) VALUES ($1, 'a@x', 'A', 'admin')`, []any{user}},
		{`INSERT INTO workflow_templates (id, key, name, created_by) VALUES ($1, 'k', 'K', $2)`, []any{tmpl, user}},
		{`INSERT INTO workflow_template_versions (id, template_id, version, currency, fields, created_by) VALUES ($1, $2, 1, 'USD', '[]', $3)`, []any{ver, tmpl, user}},
		{`INSERT INTO template_stages (id, version_id, position, name) VALUES ($1, $2, 0, 's')`, []any{stage, ver}},
	} {
		_, err := db.Exec(ctx, q.sql, q.args...)
		require.NoError(t, err)
	}

	// A user approver must use the 'any' rule.
	_, err := db.Exec(ctx, `INSERT INTO template_steps (id, stage_id, position, name, approver_type, approver_user_id, approval_rule, approval_count)
		VALUES ($1, $2, 0, 'st', 'user', $3, 'count', 2)`, uuid.New(), stage, user)
	require.ErrorContains(t, err, "template_steps_check")

	// A second current version for the same template is refused.
	_, err = db.Exec(ctx, `INSERT INTO workflow_template_versions (id, template_id, version, currency, fields, created_by) VALUES ($1, $2, 2, 'USD', '[]', $3)`, uuid.New(), tmpl, user)
	require.ErrorContains(t, err, "workflow_template_versions_current")
}
