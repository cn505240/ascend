package app_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/seed"
)

// withTemplates seeds the demo templates and returns their IDs by key.
func (e *env) withTemplates(t *testing.T) map[string]uuid.UUID {
	t.Helper()
	require.NoError(t, seed.Templates(t.Context(), e.svc))
	items, _, err := e.svc.ListTemplates(t.Context(), e.as(t, seed.Ada), true, app.Page{})
	require.NoError(t, err)
	ids := map[string]uuid.UUID{}
	for _, it := range items {
		ids[it.Key] = it.ID
	}
	return ids
}

func laptop(templateID uuid.UUID, cents int64) app.SubmitInput {
	return app.SubmitInput{TemplateID: templateID, Title: "New laptop", Fields: map[string]any{
		"amount": float64(cents), "category": "hardware", "vendor": "Apple", "justification": "Current one died",
	}}
}

func names(refs []app.UserRef) []string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.Name
	}
	return out
}

func TestSubmitSmallPurchase(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := e.withTemplates(t)
	sarah := e.as(t, seed.Sarah)

	req, err := e.svc.SubmitRequest(t.Context(), sarah, laptop(tpl["purchase-request"], 500_000))
	require.NoError(t, err)
	assert.Equal(t, "pending", req.State)
	assert.Equal(t, "Manager approval", *req.CurrentStage)
	assert.Equal(t, []string{"Bob Martin", "Mia Lopez"}, names(req.WaitingOn))
	require.Len(t, req.Stages, 3)
	assert.Equal(t, []string{"active", "skipped", "skipped"}, []string{req.Stages[0].State, req.Stages[1].State, req.Stages[2].State})
	assert.Equal(t, "condition not met: Amount > $10,000.00", *req.Stages[1].SkipReason)
	assert.Contains(t, req.FieldsText, "Amount: $5,000.00")

	audit, _, err := e.svc.RequestAudit(t.Context(), sarah, req.ID, app.Page{})
	require.NoError(t, err)
	var actions []string
	for _, a := range audit {
		actions = append(actions, a.Action)
		assert.Equal(t, "api", a.Source)
	}
	assert.Equal(t, []string{"request.submitted", "stage.skipped", "stage.skipped", "stage.activated", "task.created", "task.created"}, actions)
}

func TestPreviewRequestShowsRouteWithoutWriting(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := e.withTemplates(t)
	sarah := e.as(t, seed.Sarah)

	pv, err := e.svc.PreviewRequest(t.Context(), sarah, laptop(tpl["purchase-request"], 1_200_000))
	require.NoError(t, err)
	assert.Equal(t, "Manager approval", pv.FirstStage)
	assert.False(t, pv.Stages[1].Skipped)
	assert.Equal(t, 2, pv.Stages[1].Steps[0].Required)
	assert.Equal(t, []string{"Femi Adeyemi", "Fiona Walsh", "Frank Osei"}, sortedNames(pv.Stages[1].Steps[0].Approvers))
	assert.True(t, pv.Stages[2].Skipped)

	list, _, err := e.svc.ListRequests(t.Context(), sarah, app.ScopeMine, "", app.Page{})
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestSubmitValidation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := e.withTemplates(t)
	sarah := e.as(t, seed.Sarah)

	in := laptop(tpl["purchase-request"], 500_000)
	delete(in.Fields, "vendor")
	_, err := e.svc.SubmitRequest(t.Context(), sarah, in)
	appErr := appError(t, err, app.CodeValidation)
	assert.Equal(t, "fields.vendor", appErr.Errors[0].Path)

	in = laptop(tpl["purchase-request"], 500_000)
	in.Title = " "
	_, err = e.svc.SubmitRequest(t.Context(), sarah, in)
	requireCode(t, err, app.CodeValidation)

	_, err = e.svc.SetTemplateActive(t.Context(), e.as(t, seed.Ada), tpl["time-off"], false)
	require.NoError(t, err)
	_, err = e.svc.SubmitRequest(t.Context(), sarah, app.SubmitInput{TemplateID: tpl["time-off"], Title: "Leave",
		Fields: map[string]any{"days": 2.0, "kind": "vacation", "dates": "1-2 May"}})
	requireCode(t, err, app.CodeTemplateInactive)
}

func TestSubmitUnroutableWhenRequesterIsOnlyApprover(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := e.withTemplates(t)

	// Leo is the only member of Legal, so his own large purchase can't be routed.
	_, err := e.svc.SubmitRequest(t.Context(), e.as(t, seed.Leo), laptop(tpl["purchase-request"], 1_200_000))
	appErr := appError(t, err, app.CodeUnroutable)
	require.Len(t, appErr.Unroutable, 1)
	assert.Equal(t, "Legal", appErr.Unroutable[0].Step)
}

func TestRequestVisibility(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := e.withTemplates(t)
	ctx := t.Context()

	req, err := e.svc.SubmitRequest(ctx, e.as(t, seed.Sarah), laptop(tpl["purchase-request"], 500_000))
	require.NoError(t, err)

	for _, who := range []uuid.UUID{seed.Sarah, seed.Bob, seed.Mia, seed.Ada} {
		_, err := e.svc.GetRequest(ctx, e.as(t, who), req.ID)
		assert.NoError(t, err)
	}
	// Frank has no task on it: he gets 404, not 403, so IDs can't be probed.
	_, err = e.svc.GetRequest(ctx, e.as(t, seed.Frank), req.ID)
	requireCode(t, err, app.CodeNotFound)

	_, _, err = e.svc.ListRequests(ctx, e.as(t, seed.Frank), app.ScopeAll, "", app.Page{})
	requireCode(t, err, app.CodeForbidden)
	all, _, err := e.svc.ListRequests(ctx, e.as(t, seed.Ada), app.ScopeAll, "pending", app.Page{})
	require.NoError(t, err)
	assert.Len(t, all, 1)
}

func TestWithdrawRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := e.withTemplates(t)
	ctx := t.Context()
	sarah := e.as(t, seed.Sarah)

	req, err := e.svc.SubmitRequest(ctx, sarah, laptop(tpl["purchase-request"], 500_000))
	require.NoError(t, err)

	_, err = e.svc.WithdrawRequest(ctx, e.as(t, seed.Bob), req.ID)
	requireCode(t, err, app.CodeForbidden)
	_, err = e.svc.WithdrawRequest(ctx, e.as(t, seed.Frank), req.ID)
	requireCode(t, err, app.CodeNotFound)

	req, err = e.svc.WithdrawRequest(ctx, sarah, req.ID)
	require.NoError(t, err)
	assert.Equal(t, "withdrawn", req.State)
	assert.Empty(t, req.WaitingOn)
	for _, task := range req.Stages[0].Steps[0].Tasks {
		assert.Equal(t, "cancelled", task.State)
	}
	assert.Equal(t, "cancelled", req.Stages[0].State)

	_, err = e.svc.WithdrawRequest(ctx, sarah, req.ID)
	requireCode(t, err, app.CodeInvalidState)
}

func TestSubmitAutoApprovesWhenEveryStageIsSkipped(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	in := seed.ExpenseReport()
	in.Key = "big-expense"
	in.Definition.Stages = in.Definition.Stages[1:] // Finance only, over $1,000
	tv, err := e.svc.CreateTemplate(ctx, e.as(t, seed.Ada), in)
	require.NoError(t, err)

	req, err := e.svc.SubmitRequest(ctx, e.as(t, seed.Sarah), app.SubmitInput{TemplateID: tv.ID, Title: "Taxi",
		Fields: map[string]any{"amount": 2500.0, "category": "travel", "description": "Airport"}})
	require.NoError(t, err)
	assert.Equal(t, "approved", req.State)
	assert.NotNil(t, req.CompletedAt)
}

func TestListRequestsPaginatesAndFilters(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := e.withTemplates(t)
	ctx := t.Context()
	sarah := e.as(t, seed.Sarah)
	for range 5 {
		e.clock.Advance(time.Second)
		_, err := e.svc.SubmitRequest(ctx, sarah, laptop(tpl["purchase-request"], 500_000))
		require.NoError(t, err)
	}

	seen := map[uuid.UUID]bool{}
	page := app.Page{Limit: 2}
	pages := 0
	for {
		items, next, err := e.svc.ListRequests(ctx, sarah, app.ScopeMine, "", page)
		require.NoError(t, err)
		pages++
		for _, it := range items {
			assert.False(t, seen[it.ID], "no request appears on two pages")
			seen[it.ID] = true
		}
		if next == "" {
			break
		}
		page.Cursor = next
	}
	assert.Len(t, seen, 5)
	assert.Equal(t, 3, pages)

	approved, _, err := e.svc.ListRequests(ctx, sarah, app.ScopeMine, "approved", app.Page{})
	require.NoError(t, err)
	assert.Empty(t, approved)

	_, _, err = e.svc.ListRequests(ctx, sarah, "everyone", "", app.Page{})
	requireCode(t, err, app.CodeValidation)
}

func TestPrepareWithdraw(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := e.withTemplates(t)
	ctx := t.Context()
	req, err := e.svc.SubmitRequest(ctx, e.as(t, seed.Sarah), laptop(tpl["purchase-request"], 500_000))
	require.NoError(t, err)

	view, err := e.svc.PrepareWithdraw(ctx, e.as(t, seed.Sarah), req.ID)
	require.NoError(t, err)
	assert.Equal(t, "pending", view.State, "a dry run changes nothing")

	_, err = e.svc.PrepareWithdraw(ctx, e.as(t, seed.Bob), req.ID)
	requireCode(t, err, app.CodeForbidden)
	_, err = e.svc.PrepareWithdraw(ctx, e.as(t, seed.Frank), req.ID)
	requireCode(t, err, app.CodeNotFound)

	_, err = e.svc.WithdrawRequest(ctx, e.as(t, seed.Sarah), req.ID)
	require.NoError(t, err)
	_, err = e.svc.PrepareWithdraw(ctx, e.as(t, seed.Sarah), req.ID)
	requireCode(t, err, app.CodeInvalidState)
}

func TestRequestAuditPaginates(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := e.withTemplates(t)
	ctx := t.Context()
	req, err := e.svc.SubmitRequest(ctx, e.as(t, seed.Sarah), laptop(tpl["purchase-request"], 500_000))
	require.NoError(t, err)

	all, next, err := e.svc.RequestAudit(ctx, e.as(t, seed.Sarah), req.ID, app.Page{})
	require.NoError(t, err)
	require.Empty(t, next)

	var paged []app.AuditView
	page := app.Page{Limit: 2}
	for {
		items, next, err := e.svc.RequestAudit(ctx, e.as(t, seed.Sarah), req.ID, page)
		require.NoError(t, err)
		paged = append(paged, items...)
		if next == "" {
			break
		}
		page.Cursor = next
	}
	assert.Equal(t, all, paged, "pages concatenate to the full trail, in order")

	_, _, err = e.svc.RequestAudit(ctx, e.as(t, seed.Sarah), req.ID, app.Page{Cursor: "%%%"})
	requireCode(t, err, app.CodeValidation)
	_, _, err = e.svc.RequestAudit(ctx, e.as(t, seed.Frank), req.ID, app.Page{})
	requireCode(t, err, app.CodeNotFound)
}
