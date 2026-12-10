package app_test

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/domain"
	"github.com/cn505240/ascend/internal/seed"
)

// taskFor returns the open task assigned to who on the request.
func (e *env) taskFor(t *testing.T, requestID, who uuid.UUID) uuid.UUID {
	t.Helper()
	req, err := e.svc.GetRequest(t.Context(), e.as(t, seed.Ada), requestID)
	require.NoError(t, err)
	for _, st := range req.Stages {
		for _, sp := range st.Steps {
			for _, task := range sp.Tasks {
				if task.Assignee.ID == who && task.State == "open" {
					return task.ID
				}
			}
		}
	}
	t.Fatalf("no open task for %s", who)
	return uuid.Nil
}

func (e *env) decide(t *testing.T, who, requestID uuid.UUID, outcome domain.Outcome, comment string) app.RequestView {
	t.Helper()
	req, err := e.svc.Decide(t.Context(), e.as(t, who), e.taskFor(t, requestID, who), app.DecideInput{Outcome: outcome, Comment: comment})
	require.NoError(t, err)
	return req
}

func (e *env) submitLaptop(t *testing.T, cents int64) app.RequestView {
	t.Helper()
	tpl := e.withTemplates(t)
	req, err := e.svc.SubmitRequest(t.Context(), e.as(t, seed.Sarah), laptop(tpl["purchase-request"], cents))
	require.NoError(t, err)
	return req
}

func TestApprovalFlowThroughParallelQuorumStage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	req := e.submitLaptop(t, 1_200_000)

	req = e.decide(t, seed.Bob, req.ID, domain.OutcomeApprove, "")
	assert.Equal(t, "Finance and Legal review", *req.CurrentStage)
	assert.Equal(t, "cancelled", req.Stages[0].Steps[0].Tasks[1].State, "Mia's task is released once the step is approved")
	assert.Equal(t, []string{"Femi Adeyemi", "Fiona Walsh", "Frank Osei", "Leo Novak"}, sortedNames(req.WaitingOn))

	req = e.decide(t, seed.Frank, req.ID, domain.OutcomeApprove, "")
	assert.Equal(t, "active", req.Stages[1].Steps[0].State, "Finance needs two approvals")
	req = e.decide(t, seed.Leo, req.ID, domain.OutcomeApprove, "")
	assert.Equal(t, "approved", req.Stages[1].Steps[1].State)
	assert.Equal(t, "pending", req.State, "the parallel Finance step is still open")

	req = e.decide(t, seed.Fiona, req.ID, domain.OutcomeApprove, "Within budget")
	assert.Equal(t, "approved", req.State)
	assert.NotNil(t, req.CompletedAt)
	assert.Empty(t, req.WaitingOn)
	assert.Equal(t, "skipped", req.Stages[2].State)
	assert.Len(t, req.Decisions, 4)

	audit, _, err := e.svc.RequestAudit(t.Context(), e.as(t, seed.Sarah), req.ID, app.Page{Limit: 100})
	require.NoError(t, err)
	assert.Equal(t, "request.completed", audit[len(audit)-1].Action)
}

func TestRejectionVetoesTheRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	req := e.submitLaptop(t, 1_200_000)
	e.decide(t, seed.Bob, req.ID, domain.OutcomeApprove, "")
	e.decide(t, seed.Frank, req.ID, domain.OutcomeApprove, "")

	_, err := e.svc.Decide(t.Context(), e.as(t, seed.Leo), e.taskFor(t, req.ID, seed.Leo), app.DecideInput{Outcome: domain.OutcomeReject})
	requireCode(t, err, app.CodeValidation) // a rejection needs a comment

	req = e.decide(t, seed.Leo, req.ID, domain.OutcomeReject, "Vendor contract not reviewed")
	assert.Equal(t, "rejected", req.State)
	assert.Equal(t, "rejected", req.Stages[1].State)
	assert.Equal(t, "cancelled", req.Stages[1].Steps[0].State, "Finance is cancelled despite one approval")
	assert.Equal(t, "skipped", req.Stages[2].State, "skipped stages stay skipped")
	assert.Empty(t, req.WaitingOn)
}

func TestRequestChangesThenResubmit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	req := e.submitLaptop(t, 500_000)
	sarah := e.as(t, seed.Sarah)

	req = e.decide(t, seed.Mia, req.ID, domain.OutcomeRequestChanges, "Please attach a quote")
	assert.Equal(t, "changes_requested", req.State)

	in := laptop(req.Template.ID, 450_000)
	in.SupersedesRequestID = &req.ID
	next, err := e.svc.SubmitRequest(ctx, sarah, in)
	require.NoError(t, err)
	assert.Equal(t, req.ID, *next.SupersedesRequestID)
	assert.Equal(t, "pending", next.State)

	// Only a changes_requested request of your own can be superseded.
	in.SupersedesRequestID = &next.ID
	_, err = e.svc.SubmitRequest(ctx, sarah, in)
	requireCode(t, err, app.CodeValidation)
	in.SupersedesRequestID = &req.ID
	_, err = e.svc.SubmitRequest(ctx, e.as(t, seed.Frank), in)
	requireCode(t, err, app.CodeValidation)
}

func TestOnlyAssigneesAndDelegatesCanDecide(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	req := e.submitLaptop(t, 500_000)
	bobsTask := e.taskFor(t, req.ID, seed.Bob)

	_, err := e.svc.Decide(ctx, e.as(t, seed.Frank), bobsTask, app.DecideInput{Outcome: domain.OutcomeApprove})
	requireCode(t, err, app.CodeNotFound)
	_, err = e.svc.Decide(ctx, e.as(t, seed.Mia), bobsTask, app.DecideInput{Outcome: domain.OutcomeApprove})
	requireCode(t, err, app.CodeForbidden) // Mia can see the request but it's Bob's task

	_, err = e.svc.Decide(ctx, e.as(t, seed.Bob), bobsTask, app.DecideInput{Outcome: "maybe"})
	requireCode(t, err, app.CodeValidation)
}

func TestDelegatedDecisionRecordsBothIdentities(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	req := e.submitLaptop(t, 500_000)
	bob := e.as(t, seed.Bob)

	_, err := e.svc.CreateDelegation(ctx, bob, app.DelegationInput{DelegateID: seed.Vera, EndsAt: e.clock.Now().Add(24 * time.Hour)})
	require.NoError(t, err)

	vera := e.as(t, seed.Vera)
	inbox, _, err := e.svc.Inbox(ctx, vera, app.Page{})
	require.NoError(t, err)
	require.Len(t, inbox, 1)
	assert.Equal(t, "delegate", inbox[0].ActingAs)
	assert.Equal(t, "Bob Martin", inbox[0].OnBehalfOf.Name)
	assert.Contains(t, inbox[0].Request.FieldsText, "Amount: $5,000.00")

	preview, err := e.svc.PrepareDecision(ctx, vera, inbox[0].ID, app.DecideInput{Outcome: domain.OutcomeApprove})
	require.NoError(t, err)
	assert.Equal(t, `Approve "New laptop" from Sarah Chen (Purchase Request, step Manager) on behalf of Bob Martin.`, preview.Summary)

	got, err := e.svc.Decide(ctx, vera, inbox[0].ID, app.DecideInput{Outcome: domain.OutcomeApprove})
	require.NoError(t, err)
	assert.Equal(t, req.ID, got.ID)
	assert.Equal(t, "approved", got.State)
	require.Len(t, got.Decisions, 1)
	assert.Equal(t, "Vera Ivanova", got.Decisions[0].Actor.Name)
	assert.Equal(t, "Bob Martin", got.Decisions[0].OnBehalfOf.Name)
}

func TestDelegationLapsesAndRevocationTakesEffect(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	req := e.submitLaptop(t, 500_000)
	bobsTask := e.taskFor(t, req.ID, seed.Bob)

	d, err := e.svc.CreateDelegation(ctx, e.as(t, seed.Bob), app.DelegationInput{DelegateID: seed.Vera, EndsAt: e.clock.Now().Add(time.Hour)})
	require.NoError(t, err)
	_, err = e.svc.RevokeDelegation(ctx, e.as(t, seed.Bob), d.ID)
	require.NoError(t, err)
	_, err = e.svc.Decide(ctx, e.as(t, seed.Vera), bobsTask, app.DecideInput{Outcome: domain.OutcomeApprove})
	requireCode(t, err, app.CodeNotFound)

	_, err = e.svc.CreateDelegation(ctx, e.as(t, seed.Bob), app.DelegationInput{DelegateID: seed.Vera, EndsAt: e.clock.Now().Add(time.Hour)})
	require.NoError(t, err)
	e.clock.Advance(2 * time.Hour)
	inbox, _, err := e.svc.Inbox(ctx, e.as(t, seed.Vera), app.Page{})
	require.NoError(t, err)
	assert.Empty(t, inbox)
	_, err = e.svc.Decide(ctx, e.as(t, seed.Vera), bobsTask, app.DecideInput{Outcome: domain.OutcomeApprove})
	requireCode(t, err, app.CodeNotFound)
}

func TestSelfApprovalBlockedThroughDelegation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	req := e.submitLaptop(t, 500_000)

	_, err := e.svc.CreateDelegation(ctx, e.as(t, seed.Bob), app.DelegationInput{DelegateID: seed.Sarah, EndsAt: e.clock.Now().Add(time.Hour)})
	require.NoError(t, err)
	inbox, _, err := e.svc.Inbox(ctx, e.as(t, seed.Sarah), app.Page{})
	require.NoError(t, err)
	assert.Empty(t, inbox, "your own requests never appear in your inbox")

	_, err = e.svc.Decide(ctx, e.as(t, seed.Sarah), e.taskFor(t, req.ID, seed.Bob), app.DecideInput{Outcome: domain.OutcomeApprove})
	requireCode(t, err, app.CodeSelfApproval)
}

func TestOneDecisionPerPersonPerStage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	req := e.submitLaptop(t, 1_200_000)
	e.decide(t, seed.Bob, req.ID, domain.OutcomeApprove, "")

	// Frank delegates to Fiona; Fiona approves for herself, then tries to approve for Frank too.
	_, err := e.svc.CreateDelegation(ctx, e.as(t, seed.Frank), app.DelegationInput{DelegateID: seed.Fiona, EndsAt: e.clock.Now().Add(time.Hour)})
	require.NoError(t, err)
	e.decide(t, seed.Fiona, req.ID, domain.OutcomeApprove, "")

	before, _, err := e.svc.RequestAudit(ctx, e.as(t, seed.Ada), req.ID, app.Page{Limit: 100})
	require.NoError(t, err)
	_, err = e.svc.Decide(ctx, e.as(t, seed.Fiona), e.taskFor(t, req.ID, seed.Frank), app.DecideInput{Outcome: domain.OutcomeApprove})
	requireCode(t, err, app.CodeAlreadyDecided)
	after, _, err := e.svc.RequestAudit(ctx, e.as(t, seed.Ada), req.ID, app.Page{Limit: 100})
	require.NoError(t, err)
	assert.Len(t, after, len(before), "a refused decision writes no audit events")

	inbox, _, err := e.svc.Inbox(ctx, e.as(t, seed.Fiona), app.Page{})
	require.NoError(t, err)
	assert.Empty(t, inbox, "stages you've decided in leave your inbox")

	e.decide(t, seed.Femi, req.ID, domain.OutcomeApprove, "")
	req = e.decide(t, seed.Leo, req.ID, domain.OutcomeApprove, "")
	assert.Equal(t, "approved", req.State)
}

func TestInboxFlagsOverdueTasks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	req := e.submitLaptop(t, 1_200_000)
	e.decide(t, seed.Bob, req.ID, domain.OutcomeApprove, "")

	inbox, _, err := e.svc.Inbox(ctx, e.as(t, seed.Frank), app.Page{})
	require.NoError(t, err)
	require.Len(t, inbox, 1)
	assert.False(t, inbox[0].Overdue)
	require.NotNil(t, inbox[0].DueAt, "Finance has escalation configured")

	e.clock.Advance(49 * time.Hour)
	inbox, _, err = e.svc.Inbox(ctx, e.as(t, seed.Frank), app.Page{})
	require.NoError(t, err)
	assert.True(t, inbox[0].Overdue)

	inbox, _, err = e.svc.Inbox(ctx, e.as(t, seed.Leo), app.Page{})
	require.NoError(t, err)
	assert.False(t, inbox[0].Overdue, "Legal has no escalation")
}

func TestInFlightRequestsStayOnTheirVersion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	req := e.submitLaptop(t, 500_000)
	ada := e.as(t, seed.Ada)

	tv, err := e.svc.GetTemplate(ctx, ada, req.Template.ID)
	require.NoError(t, err)
	def := tv.CurrentVersionDetail.Definition
	def.Stages = append(def.Stages, domain.StageDef{Name: "Extra", Steps: []domain.StepDef{
		{Name: "Extra", Approver: domain.Approver{Type: domain.ApproverUser, ID: seed.Vera}, Rule: domain.RuleAny}}})
	_, err = e.svc.CreateVersion(ctx, ada, tv.ID, def)
	require.NoError(t, err)

	req = e.decide(t, seed.Bob, req.ID, domain.OutcomeApprove, "")
	assert.Equal(t, "approved", req.State, "the new stage doesn't apply to a request started on version 1")
	assert.Equal(t, 1, req.Template.Version)
}

func TestConcurrentApprovalsCountOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	in := seed.ExpenseReport()
	in.Key = "finance-any"
	in.Definition.Stages = []domain.StageDef{{Name: "Finance", Steps: []domain.StepDef{
		{Name: "Finance", Approver: domain.Approver{Type: domain.ApproverGroup, ID: seed.Finance}, Rule: domain.RuleAny}}}}
	tv, err := e.svc.CreateTemplate(ctx, e.as(t, seed.Ada), in)
	require.NoError(t, err)
	req, err := e.svc.SubmitRequest(ctx, e.as(t, seed.Sarah), app.SubmitInput{TemplateID: tv.ID, Title: "Flights",
		Fields: map[string]any{"amount": 90000.0, "category": "travel", "description": "Conference"}})
	require.NoError(t, err)

	approvers := []uuid.UUID{seed.Frank, seed.Fiona, seed.Femi}
	tasks := make([]uuid.UUID, len(approvers))
	for i, who := range approvers {
		tasks[i] = e.taskFor(t, req.ID, who)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(approvers))
	for i, who := range approvers {
		wg.Go(func() {
			_, errs[i] = e.svc.Decide(ctx, e.as(t, who), tasks[i], app.DecideInput{Outcome: domain.OutcomeApprove})
		})
	}
	wg.Wait()

	succeeded := 0
	for _, err := range errs {
		if err == nil {
			succeeded++
			continue
		}
		requireCode(t, err, app.CodeTaskNotOpen)
	}
	assert.Equal(t, 1, succeeded)
	final, err := e.svc.GetRequest(ctx, e.as(t, seed.Sarah), req.ID)
	require.NoError(t, err)
	assert.Equal(t, "approved", final.State)
	assert.Len(t, final.Decisions, 1)
}

func TestGetTask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	req := e.submitLaptop(t, 500_000)
	bobsTask := e.taskFor(t, req.ID, seed.Bob)

	task, err := e.svc.GetTask(ctx, e.as(t, seed.Bob), bobsTask)
	require.NoError(t, err)
	assert.Equal(t, "self", task.ActingAs)
	assert.Equal(t, "open", task.State)
	assert.Equal(t, "Manager", task.Step)
	assert.Equal(t, "Purchase Request", task.Request.Workflow)

	_, err = e.svc.CreateDelegation(ctx, e.as(t, seed.Bob), app.DelegationInput{DelegateID: seed.Vera, EndsAt: e.clock.Now().Add(time.Hour)})
	require.NoError(t, err)
	task, err = e.svc.GetTask(ctx, e.as(t, seed.Vera), bobsTask)
	require.NoError(t, err)
	assert.Equal(t, "delegate", task.ActingAs)
	assert.Equal(t, "Bob Martin", task.OnBehalfOf.Name)

	// The requester can see the task on her own request; an outsider can't.
	_, err = e.svc.GetTask(ctx, e.as(t, seed.Sarah), bobsTask)
	require.NoError(t, err)
	_, err = e.svc.GetTask(ctx, e.as(t, seed.Frank), bobsTask)
	requireCode(t, err, app.CodeNotFound)
	_, err = e.svc.GetTask(ctx, e.as(t, seed.Bob), uuid.New())
	requireCode(t, err, app.CodeNotFound)
}

func TestInboxPaginates(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	tpl := e.withTemplates(t)
	for range 3 {
		e.clock.Advance(time.Second)
		_, err := e.svc.SubmitRequest(ctx, e.as(t, seed.Sarah), laptop(tpl["purchase-request"], 500_000))
		require.NoError(t, err)
	}
	first, next, err := e.svc.Inbox(ctx, e.as(t, seed.Bob), app.Page{Limit: 2})
	require.NoError(t, err)
	require.Len(t, first, 2)
	require.NotEmpty(t, next)
	rest, next, err := e.svc.Inbox(ctx, e.as(t, seed.Bob), app.Page{Limit: 2, Cursor: next})
	require.NoError(t, err)
	assert.Len(t, rest, 1)
	assert.Empty(t, next)
	assert.NotEqual(t, first[0].ID, rest[0].ID)
	assert.True(t, first[0].CreatedAt.After(rest[0].CreatedAt) || first[0].CreatedAt.Equal(rest[0].CreatedAt), "newest first")
}
