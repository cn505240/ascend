package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cn505240/ascend/internal/domain"
	"github.com/cn505240/ascend/internal/store"
	"github.com/cn505240/ascend/internal/store/db"
)

// TaskRequest is the request a task belongs to, as shown in the inbox.
type TaskRequest struct {
	ID         uuid.UUID `json:"id"`
	Title      string    `json:"title"`
	Workflow   string    `json:"workflow"`
	Requester  UserRef   `json:"requester"`
	FieldsText []string  `json:"fields_text"`
}

// TaskView is an approval task.
type TaskView struct {
	ID         uuid.UUID   `json:"id"`
	Request    TaskRequest `json:"request"`
	Stage      string      `json:"stage"`
	Step       string      `json:"step"`
	State      string      `json:"state"`
	Assignee   UserRef     `json:"assignee"`
	ActingAs   string      `json:"acting_as"` // "self" or "delegate"
	OnBehalfOf *UserRef    `json:"on_behalf_of,omitempty"`
	CreatedAt  time.Time   `json:"created_at"`
	DueAt      *time.Time  `json:"due_at,omitempty"`
	Overdue    bool        `json:"overdue"`
}

// DecideInput is an approver's decision.
type DecideInput struct {
	Outcome domain.Outcome `json:"outcome"`
	Comment string         `json:"comment,omitempty"`
}

// DecisionPreview describes a decision before it is made, for confirmation.
type DecisionPreview struct {
	Task    TaskView       `json:"task"`
	Outcome domain.Outcome `json:"outcome"`
	Comment string         `json:"comment,omitempty"`
	Summary string         `json:"summary"`
}

// Inbox lists the open tasks the caller can act on now: their own, and those of people who
// have delegated to them. Their own requests and stages they've already decided are excluded.
func (s *Service) Inbox(ctx context.Context, p Principal, page Page) ([]TaskView, string, error) {
	limit, ct, cid, err := page.keyset()
	if err != nil {
		return nil, "", err
	}
	q := s.store.Q(ctx)
	now := s.Now()
	rows, err := q.ListActionableTasks(ctx, db.ListActionableTasksParams{UserID: p.UserID, Now: now, CursorTime: ct, CursorID: cid, Lim: limit})
	if err != nil {
		return nil, "", err
	}
	rows, next := paginate(rows, limit, func(r db.ListActionableTasksRow) (time.Time, uuid.UUID) { return r.CreatedAt, r.ID })
	d, err := loadDirectory(ctx, q)
	if err != nil {
		return nil, "", err
	}
	versions := map[uuid.UUID]loadedVersion{}
	out := make([]TaskView, 0, len(rows))
	for _, r := range rows {
		lv, ok := versions[r.TemplateVersionID]
		if !ok {
			if lv, err = loadVersion(ctx, q, r.TemplateVersionID); err != nil {
				return nil, "", err
			}
			versions[r.TemplateVersionID] = lv
		}
		workflow, err := s.templateRef(ctx, q, r.TemplateVersionID)
		if err != nil {
			return nil, "", err
		}
		tv := TaskView{ID: r.ID, Stage: r.StageName, Step: r.StepName, State: "open", Assignee: d.ref(r.AssigneeID),
			ActingAs: "self", CreatedAt: r.CreatedAt, DueAt: r.DueAt, Overdue: r.DueAt != nil && now.After(*r.DueAt),
			Request: TaskRequest{ID: r.RequestID, Title: r.Title, Workflow: workflow.Name, Requester: d.ref(r.RequesterID),
				FieldsText: valuesText(lv.def, r.Fields)}}
		if r.AssigneeID != p.UserID {
			tv.ActingAs, tv.OnBehalfOf = "delegate", ptr(d.ref(r.AssigneeID))
		}
		out = append(out, tv)
	}
	return out, next, nil
}

func valuesText(def domain.TemplateDef, raw json.RawMessage) []string {
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	values, err := domain.ValidateValues(def.Fields, m)
	if err != nil {
		return []string{}
	}
	return fieldsText(def, values)
}

// taskContext is a task with everything needed to decide on it.
type taskContext struct {
	task    db.Task
	request db.Request
	stage   db.RequestStage
	step    db.RequestStep
	steps   []db.RequestStep // every step of the request
	stages  []db.RequestStage
}

func (s *Service) loadTaskContext(ctx context.Context, q *db.Queries, taskID uuid.UUID, lock bool) (taskContext, error) {
	t, err := q.GetTask(ctx, taskID)
	if err != nil {
		if store.IsNotFound(err) {
			return taskContext{}, notFound("task")
		}
		return taskContext{}, err
	}
	var r db.Request
	if lock {
		// Serialise every transition on this request, then re-read the task under the lock.
		if r, err = q.LockRequest(ctx, t.RequestID); err != nil {
			return taskContext{}, err
		}
		if t, err = q.GetTask(ctx, taskID); err != nil {
			return taskContext{}, err
		}
	} else if r, err = q.GetRequest(ctx, t.RequestID); err != nil {
		return taskContext{}, err
	}
	tc := taskContext{task: t, request: r}
	if tc.steps, err = q.ListRequestSteps(ctx, r.ID); err != nil {
		return taskContext{}, err
	}
	if tc.stages, err = q.ListRequestStages(ctx, r.ID); err != nil {
		return taskContext{}, err
	}
	for _, sp := range tc.steps {
		if sp.ID == t.RequestStepID {
			tc.step = sp
		}
	}
	for _, st := range tc.stages {
		if st.ID == tc.step.RequestStageID {
			tc.stage = st
		}
	}
	return tc, nil
}

// authorizeDecision checks p may decide the task now, and returns whose behalf they act on
// (nil when it's their own task).
func (s *Service) authorizeDecision(ctx context.Context, q *db.Queries, p Principal, tc taskContext) (*uuid.UUID, error) {
	var onBehalfOf *uuid.UUID
	if tc.task.AssigneeID != p.UserID {
		delegated, err := q.ActiveDelegationExists(ctx, db.ActiveDelegationExistsParams{
			DelegatorID: tc.task.AssigneeID, DelegateID: p.UserID, Now: s.Now()})
		if err != nil {
			return nil, err
		}
		if !delegated {
			if ok, err := s.canView(ctx, q, p, tc.request); err != nil || !ok {
				return nil, notFound("task")
			}
			return nil, forbidden("this task is not assigned to you and you hold no active delegation for it")
		}
		onBehalfOf = &tc.task.AssigneeID
	}
	if tc.task.State != "open" {
		return nil, conflict(CodeTaskNotOpen, "this task is %s", tc.task.State)
	}
	if err := domain.CanDecide(domain.RequestState(tc.request.State)); err != nil {
		return nil, fromDomain(err)
	}
	if tc.request.RequesterID == p.UserID {
		return nil, &Error{Code: CodeSelfApproval, Status: 403, Detail: "you can't decide on your own request"}
	}
	decided, err := q.HasDecidedInStage(ctx, db.HasDecidedInStageParams{RequestStageID: tc.stage.ID, ActorID: p.UserID})
	if err != nil {
		return nil, err
	}
	if decided {
		return nil, conflict(CodeAlreadyDecided, "you have already decided in the %q stage; each person decides once per stage", tc.stage.Name)
	}
	return onBehalfOf, nil
}

func validateDecideInput(in DecideInput) error {
	if !in.Outcome.Valid() {
		return invalid("outcome", "invalid", "outcome must be approve, reject or request_changes")
	}
	if in.Outcome != domain.OutcomeApprove && strings.TrimSpace(in.Comment) == "" {
		return invalid("comment", "required", "a comment is required to %s", strings.ReplaceAll(string(in.Outcome), "_", " "))
	}
	return nil
}

// GetTask returns a task the caller can see.
func (s *Service) GetTask(ctx context.Context, p Principal, id uuid.UUID) (TaskView, error) {
	q := s.store.Q(ctx)
	tc, err := s.loadTaskContext(ctx, q, id, false)
	if err != nil {
		return TaskView{}, err
	}
	if ok, err := s.canView(ctx, q, p, tc.request); err != nil || !ok {
		if err != nil {
			return TaskView{}, err
		}
		return TaskView{}, notFound("task")
	}
	return s.taskView(ctx, q, p, tc)
}

func (s *Service) taskView(ctx context.Context, q *db.Queries, p Principal, tc taskContext) (TaskView, error) {
	d, err := loadDirectory(ctx, q)
	if err != nil {
		return TaskView{}, err
	}
	lv, err := loadVersion(ctx, q, tc.request.TemplateVersionID)
	if err != nil {
		return TaskView{}, err
	}
	workflow, err := s.templateRef(ctx, q, tc.request.TemplateVersionID)
	if err != nil {
		return TaskView{}, err
	}
	now := s.Now()
	tv := TaskView{ID: tc.task.ID, Stage: tc.stage.Name, Step: tc.step.Name, State: tc.task.State,
		Assignee: d.ref(tc.task.AssigneeID), ActingAs: "self", CreatedAt: tc.task.CreatedAt, DueAt: tc.step.DueAt,
		Overdue: tc.task.State == "open" && tc.step.DueAt != nil && now.After(*tc.step.DueAt),
		Request: TaskRequest{ID: tc.request.ID, Title: tc.request.Title, Workflow: workflow.Name,
			Requester: d.ref(tc.request.RequesterID), FieldsText: valuesText(lv.def, tc.request.Fields)}}
	if tc.task.AssigneeID != p.UserID {
		tv.ActingAs, tv.OnBehalfOf = "delegate", ptr(d.ref(tc.task.AssigneeID))
	}
	return tv, nil
}

// PrepareDecision checks a decision would be allowed and describes it, without making it.
func (s *Service) PrepareDecision(ctx context.Context, p Principal, taskID uuid.UUID, in DecideInput) (DecisionPreview, error) {
	if err := validateDecideInput(in); err != nil {
		return DecisionPreview{}, err
	}
	q := s.store.Q(ctx)
	tc, err := s.loadTaskContext(ctx, q, taskID, false)
	if err != nil {
		return DecisionPreview{}, err
	}
	if _, err := s.authorizeDecision(ctx, q, p, tc); err != nil {
		return DecisionPreview{}, err
	}
	tv, err := s.taskView(ctx, q, p, tc)
	if err != nil {
		return DecisionPreview{}, err
	}
	verb := map[domain.Outcome]string{domain.OutcomeApprove: "Approve", domain.OutcomeReject: "Reject",
		domain.OutcomeRequestChanges: "Request changes to"}[in.Outcome]
	summary := fmt.Sprintf("%s %q from %s (%s, step %s)", verb, tv.Request.Title, tv.Request.Requester.Name, tv.Request.Workflow, tv.Step)
	if tv.OnBehalfOf != nil {
		summary += " on behalf of " + tv.OnBehalfOf.Name
	}
	switch in.Outcome {
	case domain.OutcomeReject:
		summary += ". This rejects the whole request and can't be undone"
	case domain.OutcomeRequestChanges:
		summary += ". This closes the request and sends it back to the requester"
	}
	return DecisionPreview{Task: tv, Outcome: in.Outcome, Comment: in.Comment, Summary: summary + "."}, nil
}

// Decide records a decision on a task and advances the request: quorum met moves to the next
// stage (or approves the request); any rejection or change request ends the request at once.
func (s *Service) Decide(ctx context.Context, p Principal, taskID uuid.UUID, in DecideInput) (RequestView, error) {
	if err := validateDecideInput(in); err != nil {
		return RequestView{}, err
	}
	var requestID uuid.UUID
	err := s.store.InTx(ctx, func(q *db.Queries) error {
		tc, err := s.loadTaskContext(ctx, q, taskID, true)
		if err != nil {
			return err
		}
		requestID = tc.request.ID
		onBehalfOf, err := s.authorizeDecision(ctx, q, p, tc)
		if err != nil {
			return err
		}
		now := s.Now()
		var comment *string
		if c := strings.TrimSpace(in.Comment); c != "" {
			comment = &c
		}
		if err := q.InsertDecision(ctx, db.InsertDecisionParams{ID: newID(), TaskID: taskID, RequestID: tc.request.ID,
			RequestStageID: tc.stage.ID, ActorID: p.UserID, OnBehalfOfID: onBehalfOf, Outcome: string(in.Outcome),
			Comment: comment, CreatedAt: now}); err != nil {
			switch store.ConstraintName(err) {
			case "decisions_request_stage_id_actor_id_key":
				return conflict(CodeAlreadyDecided, "you have already decided in this stage")
			case "decisions_task_id_key":
				return conflict(CodeTaskNotOpen, "this task has already been decided")
			}
			return err
		}
		taskState := map[domain.Outcome]string{domain.OutcomeApprove: "approved", domain.OutcomeReject: "rejected",
			domain.OutcomeRequestChanges: "changes_requested"}[in.Outcome]
		if err := q.CloseTask(ctx, db.CloseTaskParams{ID: taskID, State: taskState, ClosedAt: &now}); err != nil {
			return err
		}
		if err := s.record(ctx, q, auditEvent{Actor: &p.UserID, OnBehalfOf: onBehalfOf, Action: "task.decided",
			EntityType: "task", EntityID: taskID, RequestID: &tc.request.ID,
			After: map[string]any{"outcome": in.Outcome, "comment": comment, "stage": tc.stage.Name, "step": tc.step.Name}}); err != nil {
			return err
		}
		return s.advance(ctx, q, p, tc, onBehalfOf)
	})
	if err != nil {
		return RequestView{}, err
	}
	return s.GetRequest(ctx, p, requestID)
}

// advance applies the step's tally after a decision.
func (s *Service) advance(ctx context.Context, q *db.Queries, p Principal, tc taskContext, onBehalfOf *uuid.UUID) error {
	tally, err := q.TallyStep(ctx, tc.step.ID)
	if err != nil {
		return err
	}
	outcome := domain.Tally{Required: int(tc.step.RequiredApprovals), Approvals: int(tally.Approvals),
		Rejections: int(tally.Rejections), ChangeRequests: int(tally.ChangeRequests)}.Outcome()
	if outcome == domain.StepActive {
		return nil
	}
	now := s.Now()
	if err := q.UpdateRequestStep(ctx, db.UpdateRequestStepParams{ID: tc.step.ID, State: string(outcome),
		RequiredApprovals: tc.step.RequiredApprovals, DueAt: tc.step.DueAt}); err != nil {
		return err
	}
	if err := s.record(ctx, q, auditEvent{Action: "step." + string(outcome), EntityType: "request_step",
		EntityID: tc.step.ID, RequestID: &tc.request.ID, After: map[string]any{"step": tc.step.Name, "tally": tally}}); err != nil {
		return err
	}

	switch outcome {
	case domain.StepRejected, domain.StepChangesRequested:
		if err := q.UpdateRequestStage(ctx, db.UpdateRequestStageParams{ID: tc.stage.ID, State: string(outcome), CompletedAt: &now}); err != nil {
			return err
		}
		final, reason := domain.RequestRejected, "request_rejected"
		if outcome == domain.StepChangesRequested {
			final, reason = domain.RequestChangesRequested, "changes_requested"
		}
		return s.finish(ctx, q, tc.request, final, reason, &p.UserID, onBehalfOf)
	}

	// The step is approved: release its other approvers.
	reason := "step_approved"
	cancelled, err := q.CancelOpenTasksForStep(ctx, db.CancelOpenTasksForStepParams{RequestStepID: tc.step.ID, CancelReason: &reason, ClosedAt: &now})
	if err != nil {
		return err
	}
	for _, id := range cancelled {
		if err := s.record(ctx, q, auditEvent{Action: "task.cancelled", EntityType: "task", EntityID: id,
			RequestID: &tc.request.ID, After: map[string]any{"reason": reason}}); err != nil {
			return err
		}
	}
	for _, sp := range tc.steps {
		if sp.RequestStageID == tc.stage.ID && sp.ID != tc.step.ID && sp.State != string(domain.StepApproved) {
			return nil // a parallel step is still open
		}
	}
	if err := q.UpdateRequestStage(ctx, db.UpdateRequestStageParams{ID: tc.stage.ID, State: "approved", CompletedAt: &now}); err != nil {
		return err
	}
	if err := s.record(ctx, q, auditEvent{Action: "stage.approved", EntityType: "request_stage", EntityID: tc.stage.ID,
		RequestID: &tc.request.ID, After: map[string]any{"stage": tc.stage.Name}}); err != nil {
		return err
	}
	for _, next := range tc.stages {
		if next.Position <= tc.stage.Position || next.State != "planned" {
			continue
		}
		var steps []db.RequestStep
		for _, sp := range tc.steps {
			if sp.RequestStageID == next.ID {
				steps = append(steps, sp)
			}
		}
		lv, err := loadVersion(ctx, q, tc.request.TemplateVersionID)
		if err != nil {
			return err
		}
		d, err := loadDirectory(ctx, q)
		if err != nil {
			return err
		}
		if err := s.activateStage(ctx, q, d, tc.request.ID, tc.request.RequesterID, next, steps, lv.def.Stages[next.Position], now); err != nil {
			return err
		}
		return q.UpdateRequestState(ctx, db.UpdateRequestStateParams{ID: tc.request.ID, State: tc.request.State,
			CurrentStagePosition: &next.Position, UpdatedAt: now})
	}
	return s.finish(ctx, q, tc.request, domain.RequestApproved, "request_approved", &p.UserID, onBehalfOf)
}
