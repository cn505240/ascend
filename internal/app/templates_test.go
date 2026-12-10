package app_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/domain"
	"github.com/cn505240/ascend/internal/seed"
)

func TestCreateTemplate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	ada := e.as(t, seed.Ada)

	in := seed.PurchaseRequest()
	view, err := e.svc.CreateTemplate(ctx, ada, in)
	require.NoError(t, err)
	assert.Equal(t, 1, view.CurrentVersion)
	assert.Equal(t, in.Definition, view.CurrentVersionDetail.Definition, "definition round-trips through the normalised tables")
	assert.Equal(t, []string{
		"1. Manager approval: Manager (any of Managers)",
		"2. Finance and Legal review, when Amount > $10,000.00: Finance (2 of Finance) and Legal (any of Legal), in parallel",
		"3. VP approval, when Amount > $50,000.00: VP (any of VP)",
	}, view.CurrentVersionDetail.Route)

	audit, err := e.store.Q(ctx).ListAuditByEntity(ctx, dbAuditByEntity("workflow_template", view.ID))
	require.NoError(t, err)
	require.Len(t, audit, 1)
	assert.Equal(t, "template.created", audit[0].Action)

	_, err = e.svc.CreateTemplate(ctx, ada, in)
	appErr := appError(t, err, app.CodeValidation)
	assert.Equal(t, "key", appErr.Errors[0].Path)
}

func TestCreateTemplateRequiresPermission(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, err := e.svc.CreateTemplate(t.Context(), e.as(t, seed.Sarah), seed.TimeOff())
	requireCode(t, err, app.CodeForbidden)
}

func TestCreateTemplateValidation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	in := seed.TimeOff()
	in.Definition.Stages[0].Steps[0].Approver.ID = uuid.New()
	_, err := e.svc.CreateTemplate(t.Context(), e.as(t, seed.Ada), in)
	appErr := appError(t, err, app.CodeValidation)
	assert.Equal(t, "stages[0].steps[0].approver.id", appErr.Errors[0].Path)
}

func TestTemplateVersionsAndDeactivation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	ada := e.as(t, seed.Ada)

	view, err := e.svc.CreateTemplate(ctx, ada, seed.TimeOff())
	require.NoError(t, err)

	e.clock.Advance(time.Minute)
	def := view.CurrentVersionDetail.Definition
	def.Stages = append(def.Stages, domain.StageDef{Name: "HR", Steps: []domain.StepDef{
		{Name: "HR", Approver: domain.Approver{Type: domain.ApproverUser, ID: seed.Vera}, Rule: domain.RuleAny}}})
	v2, err := e.svc.CreateVersion(ctx, ada, view.ID, def)
	require.NoError(t, err)
	assert.Equal(t, 2, v2.CurrentVersion)
	assert.Len(t, v2.Versions, 2)

	v1, err := e.svc.GetVersion(ctx, ada, view.ID, 1)
	require.NoError(t, err)
	assert.False(t, v1.Current)
	assert.Len(t, v1.Definition.Stages, 1, "old versions are immutable")

	list, _, err := e.svc.ListTemplates(ctx, e.as(t, seed.Sarah), false, app.Page{})
	require.NoError(t, err)
	require.Len(t, list, 1)

	_, err = e.svc.SetTemplateActive(ctx, ada, view.ID, false)
	require.NoError(t, err)
	list, _, err = e.svc.ListTemplates(ctx, ada, false, app.Page{})
	require.NoError(t, err)
	assert.Empty(t, list)
	list, _, err = e.svc.ListTemplates(ctx, ada, true, app.Page{})
	require.NoError(t, err)
	assert.Len(t, list, 1)
}

func TestListTemplatesPaginates(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	require.NoError(t, seed.Templates(ctx, e.svc))
	sarah := e.as(t, seed.Sarah)

	var keys []string
	page := app.Page{Limit: 2}
	for {
		items, next, err := e.svc.ListTemplates(ctx, sarah, false, page)
		require.NoError(t, err)
		for _, it := range items {
			keys = append(keys, it.Key)
		}
		if next == "" {
			break
		}
		page.Cursor = next
	}
	assert.ElementsMatch(t, []string{"purchase-request", "expense-report", "time-off"}, keys)

	_, _, err := e.svc.ListTemplates(ctx, sarah, false, app.Page{Cursor: "not-a-cursor"})
	requireCode(t, err, app.CodeValidation)
}

func TestPreviewTemplate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	ada := e.as(t, seed.Ada)

	pv, err := e.svc.PreviewTemplate(ctx, ada, seed.PurchaseRequest())
	require.NoError(t, err)
	assert.Equal(t, "Purchase Request", pv.Name)
	assert.Contains(t, pv.Fields, "Amount (money, required)")
	assert.Len(t, pv.Route, 3)
	list, _, err := e.svc.ListTemplates(ctx, ada, true, app.Page{})
	require.NoError(t, err)
	assert.Empty(t, list, "a preview creates nothing")

	_, err = e.svc.PreviewTemplate(ctx, e.as(t, seed.Sarah), seed.PurchaseRequest())
	requireCode(t, err, app.CodeForbidden)

	bad := seed.PurchaseRequest()
	bad.Key = "Not A Key"
	_, err = e.svc.PreviewTemplate(ctx, ada, bad)
	requireCode(t, err, app.CodeValidation)
	bad = seed.PurchaseRequest()
	bad.Name = " "
	_, err = e.svc.PreviewTemplate(ctx, ada, bad)
	requireCode(t, err, app.CodeValidation)
}

func TestTemplateErrorsForUnknownIDs(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	ada := e.as(t, seed.Ada)
	_, err := e.svc.GetTemplate(ctx, ada, uuid.New())
	requireCode(t, err, app.CodeNotFound)
	_, err = e.svc.GetVersion(ctx, ada, uuid.New(), 1)
	requireCode(t, err, app.CodeNotFound)
	_, err = e.svc.CreateVersion(ctx, ada, uuid.New(), seed.TimeOff().Definition)
	requireCode(t, err, app.CodeNotFound)
	_, err = e.svc.SetTemplateActive(ctx, ada, uuid.New(), false)
	requireCode(t, err, app.CodeNotFound)
	_, err = e.svc.CreateVersion(ctx, e.as(t, seed.Sarah), uuid.New(), seed.TimeOff().Definition)
	requireCode(t, err, app.CodeForbidden)
}

func TestReactivateTemplate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	ada := e.as(t, seed.Ada)
	tv, err := e.svc.CreateTemplate(ctx, ada, seed.TimeOff())
	require.NoError(t, err)

	tv, err = e.svc.SetTemplateActive(ctx, ada, tv.ID, true)
	require.NoError(t, err, "activating an active template is a no-op")
	assert.True(t, tv.Active)
	_, err = e.svc.SetTemplateActive(ctx, ada, tv.ID, false)
	require.NoError(t, err)
	tv, err = e.svc.SetTemplateActive(ctx, ada, tv.ID, true)
	require.NoError(t, err)
	assert.True(t, tv.Active)

	audit, err := e.store.Q(ctx).ListAuditByEntity(ctx, dbAuditByEntity("workflow_template", tv.ID))
	require.NoError(t, err)
	var actions []string
	for _, a := range audit {
		actions = append(actions, a.Action)
	}
	assert.Equal(t, []string{"template.created", "template.deactivated", "template.activated"}, actions)
}
