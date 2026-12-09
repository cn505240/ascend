package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cn505240/ascend/internal/domain"
	"github.com/cn505240/ascend/internal/store"
	"github.com/cn505240/ascend/internal/store/db"
)

// SubmitInput asks for approval of something.
type SubmitInput struct {
	TemplateID          uuid.UUID      `json:"template_id"`
	Title               string         `json:"title"`
	Fields              map[string]any `json:"fields"`
	SupersedesRequestID *uuid.UUID     `json:"supersedes_request_id,omitempty"`
}

// TemplateRef identifies the template version a request runs on.
type TemplateRef struct {
	ID      uuid.UUID `json:"id"`
	Key     string    `json:"key"`
	Name    string    `json:"name"`
	Version int       `json:"version"`
}

// PlannedStepView is one step of a planned route.
type PlannedStepView struct {
	Name      string    `json:"name"`
	Required  int       `json:"required_approvals"`
	Approvers []UserRef `json:"approvers"`
}

// PlannedStageView is one stage of a planned route.
type PlannedStageView struct {
	Position   int               `json:"position"`
	Name       string            `json:"name"`
	Skipped    bool              `json:"skipped"`
	SkipReason string            `json:"skip_reason,omitempty"`
	Steps      []PlannedStepView `json:"steps"`
}

// RoutePreview is what submitting would do, without doing it.
type RoutePreview struct {
	Template   TemplateRef        `json:"template"`
	Title      string             `json:"title"`
	Fields     []string           `json:"fields"`
	Stages     []PlannedStageView `json:"stages"`
	FirstStage string             `json:"first_stage,omitempty"`
	// FirstApprovers are the people who will be asked first.
	FirstApprovers []UserRef `json:"first_approvers"`
	AutoApproved   bool      `json:"auto_approved"`
}

// TaskRef is a task as shown on a request.
type TaskRef struct {
	ID           uuid.UUID `json:"id"`
	Assignee     UserRef   `json:"assignee"`
	State        string    `json:"state"`
	CancelReason *string   `json:"cancel_reason,omitempty"`
}

// StepView is a step of a request.
type StepView struct {
	ID                uuid.UUID  `json:"id"`
	Name              string     `json:"name"`
	State             string     `json:"state"`
	RequiredApprovals int        `json:"required_approvals"`
	Approvals         int        `json:"approvals"`
	DueAt             *time.Time `json:"due_at,omitempty"`
	Overdue           bool       `json:"overdue"`
	Tasks             []TaskRef  `json:"tasks"`
}

// StageView is a stage of a request.
type StageView struct {
	ID          uuid.UUID  `json:"id"`
	Position    int        `json:"position"`
	Name        string     `json:"name"`
	State       string     `json:"state"`
	SkipReason  *string    `json:"skip_reason,omitempty"`
	ActivatedAt *time.Time `json:"activated_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	Steps       []StepView `json:"steps"`
}

// DecisionView is a recorded decision.
type DecisionView struct {
	ID         uuid.UUID `json:"id"`
	TaskID     uuid.UUID `json:"task_id"`
	Stage      string    `json:"stage"`
	Step       string    `json:"step"`
	Actor      UserRef   `json:"actor"`
	OnBehalfOf *UserRef  `json:"on_behalf_of,omitempty"`
	Outcome    string    `json:"outcome"`
	Comment    *string   `json:"comment,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// RequestView is a request with its full route and history.
type RequestView struct {
	ID                  uuid.UUID       `json:"id"`
	Title               string          `json:"title"`
	State               string          `json:"state"`
	Template            TemplateRef     `json:"template"`
	Requester           UserRef         `json:"requester"`
	Fields              json.RawMessage `json:"fields"`
	FieldsText          []string        `json:"fields_text"`
	SupersedesRequestID *uuid.UUID      `json:"supersedes_request_id,omitempty"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
	CompletedAt         *time.Time      `json:"completed_at,omitempty"`
	CurrentStage        *string         `json:"current_stage,omitempty"`
	WaitingOn           []UserRef       `json:"waiting_on"`
	Stages              []StageView     `json:"stages"`
	Decisions           []DecisionView  `json:"decisions"`
}

// RequestSummary is a request in a list.
type RequestSummary struct {
	ID          uuid.UUID       `json:"id"`
	Title       string          `json:"title"`
	State       string          `json:"state"`
	Template    TemplateRef     `json:"template"`
	Requester   UserRef         `json:"requester"`
	Fields      json.RawMessage `json:"fields"`
	CreatedAt   time.Time       `json:"created_at"`
	CompletedAt *time.Time      `json:"completed_at,omitempty"`
}

// prepared is a validated submission and its route.
type prepared struct {
	template db.WorkflowTemplate
	version  loadedVersion
	values   domain.Values
	plan     domain.Plan
	dir      *directory
}

func (s *Service) prepareSubmit(ctx context.Context, q *db.Queries, p Principal, in SubmitInput) (prepared, error) {
	if err := require(p, PermRequestsSubmit); err != nil {
		return prepared{}, err
	}
	t, err := q.GetTemplate(ctx, in.TemplateID)
	if err != nil {
		if store.IsNotFound(err) {
			return prepared{}, invalid("template_id", "not_found", "no workflow template with id %s", in.TemplateID)
		}
		return prepared{}, err
	}
	if !t.Active {
		return prepared{}, &Error{Code: CodeTemplateInactive, Status: http.StatusUnprocessableEntity,
			Detail: fmt.Sprintf("workflow %q is not accepting new requests", t.Name)}
	}
	cur, err := q.GetCurrentVersion(ctx, t.ID)
	if err != nil {
		return prepared{}, err
	}
	lv, err := loadVersion(ctx, q, cur.ID)
	if err != nil {
		return prepared{}, err
	}
	if strings.TrimSpace(in.Title) == "" {
		return prepared{}, invalid("title", "required", "title is required")
	}
	if in.Fields == nil {
		in.Fields = map[string]any{}
	}
	values, err := domain.ValidateValues(lv.def.Fields, in.Fields)
	if err != nil {
		return prepared{}, fromDomain(err)
	}
	if in.SupersedesRequestID != nil {
		old, err := q.GetRequest(ctx, *in.SupersedesRequestID)
		if err != nil || old.RequesterID != p.UserID {
			return prepared{}, invalid("supersedes_request_id", "not_found", "you have no request with id %s", *in.SupersedesRequestID)
		}
		if err := domain.CanSupersede(domain.RequestState(old.State)); err != nil {
			return prepared{}, invalid("supersedes_request_id", "invalid_state", "%s", err)
		}
	}
	d, err := loadDirectory(ctx, q)
	if err != nil {
		return prepared{}, err
	}
	plan, err := domain.PlanRoute(lv.def, values, p.UserID, d)
	if err != nil {
		return prepared{}, fromDomain(err)
	}
	return prepared{template: t, version: lv, values: values, plan: plan, dir: d}, nil
}

// PreviewRequest validates a submission and returns its planned route, without writing.
func (s *Service) PreviewRequest(ctx context.Context, p Principal, in SubmitInput) (RoutePreview, error) {
	pr, err := s.prepareSubmit(ctx, s.store.Q(ctx), p, in)
	if err != nil {
		return RoutePreview{}, err
	}
	pv := RoutePreview{
		Template:       TemplateRef{ID: pr.template.ID, Key: pr.template.Key, Name: pr.template.Name, Version: int(pr.version.version.Version)},
		Title:          in.Title,
		Fields:         fieldsText(pr.version.def, pr.values),
		FirstApprovers: []UserRef{},
	}
	for i, st := range pr.plan.Stages {
		sv := PlannedStageView{Position: i, Name: st.Name, Skipped: st.Skipped, SkipReason: st.SkipReason, Steps: []PlannedStepView{}}
		for _, a := range st.Steps {
			step := PlannedStepView{Name: a.Name, Required: a.Required, Approvers: []UserRef{}}
			for _, id := range a.Assignees {
				step.Approvers = append(step.Approvers, pr.dir.ref(id))
			}
			sv.Steps = append(sv.Steps, step)
		}
		pv.Stages = append(pv.Stages, sv)
	}
	if first := pr.plan.FirstActive(); first >= 0 {
		pv.FirstStage = pr.plan.Stages[first].Name
		for _, step := range pv.Stages[first].Steps {
			pv.FirstApprovers = append(pv.FirstApprovers, step.Approvers...)
		}
	} else {
		pv.AutoApproved = true
	}
	return pv, nil
}

func fieldsText(def domain.TemplateDef, values domain.Values) []string {
	out := []string{}
	for _, f := range def.Fields {
		v, ok := values[f.Name]
		if !ok {
			continue
		}
		text := fmt.Sprint(v)
		if f.Type == domain.FieldMoney {
			if n, ok := v.(int64); ok {
				text = domain.FormatMoney(n, def.Currency)
			}
		}
		out = append(out, f.Label+": "+text)
	}
	return out
}

// SubmitRequest creates a request, records its planned route and activates its first stage.
// If every stage is skipped, the request is approved at once.
func (s *Service) SubmitRequest(ctx context.Context, p Principal, in SubmitInput) (RequestView, error) {
	id := newID()
	err := s.store.InTx(ctx, func(q *db.Queries) error {
		pr, err := s.prepareSubmit(ctx, q, p, in)
		if err != nil {
			return err
		}
		now := s.Now()
		fields, err := json.Marshal(pr.values)
		if err != nil {
			return err
		}
		first := pr.plan.FirstActive()
		state, stagePos := string(domain.RequestPending), (*int32)(nil)
		var completed *time.Time
		if first < 0 {
			state, completed = string(domain.RequestApproved), &now
		} else {
			stagePos = ptr(int32(first))
		}
		if err := q.InsertRequest(ctx, db.InsertRequestParams{ID: id, TemplateVersionID: pr.version.version.ID,
			RequesterID: p.UserID, Title: in.Title, Fields: fields, State: state,
			SupersedesRequestID: in.SupersedesRequestID, CurrentStagePosition: stagePos, CreatedAt: now, CompletedAt: completed}); err != nil {
			return err
		}
		if err := s.record(ctx, q, auditEvent{Actor: &p.UserID, Action: "request.submitted", EntityType: "request",
			EntityID: id, RequestID: &id, After: map[string]any{"title": in.Title, "fields": pr.values,
				"template_version_id": pr.version.version.ID, "supersedes_request_id": in.SupersedesRequestID}}); err != nil {
			return err
		}

		var activeStage db.RequestStage
		var activeSteps []db.RequestStep
		for i, st := range pr.plan.Stages {
			row := db.RequestStage{ID: newID(), RequestID: id, TemplateStageID: pr.version.stageIDs[i],
				Position: int32(i), Name: st.Name, State: "planned"}
			if st.Skipped {
				row.State, row.SkipReason = "skipped", ptr(st.SkipReason)
			}
			if err := q.InsertRequestStage(ctx, db.InsertRequestStageParams{ID: row.ID, RequestID: id,
				TemplateStageID: row.TemplateStageID, Position: row.Position, Name: row.Name, State: row.State,
				SkipReason: row.SkipReason}); err != nil {
				return err
			}
			if st.Skipped {
				if err := s.record(ctx, q, auditEvent{Action: "stage.skipped", EntityType: "request_stage",
					EntityID: row.ID, RequestID: &id, After: map[string]any{"stage": st.Name, "reason": st.SkipReason}}); err != nil {
					return err
				}
				continue
			}
			for j, a := range st.Steps {
				step := db.RequestStep{ID: newID(), RequestStageID: row.ID, TemplateStepID: pr.version.stepIDs[i][j],
					Position: int32(j), Name: a.Name, RequiredApprovals: int32(a.Required), State: string(domain.StepPending)}
				if err := q.InsertRequestStep(ctx, db.InsertRequestStepParams{ID: step.ID, RequestStageID: step.RequestStageID,
					TemplateStepID: step.TemplateStepID, Position: step.Position, Name: step.Name,
					RequiredApprovals: step.RequiredApprovals, State: step.State}); err != nil {
					return err
				}
				if i == first {
					activeSteps = append(activeSteps, step)
				}
			}
			if i == first {
				activeStage = row
			}
		}
		if first < 0 {
			return s.record(ctx, q, auditEvent{Action: "request.completed", EntityType: "request", EntityID: id,
				RequestID: &id, After: map[string]any{"state": state, "reason": "no stage applied, so no approval was required"}})
		}
		return s.activateStage(ctx, q, pr.dir, id, p.UserID, activeStage, activeSteps, pr.version.def.Stages[first], now)
	})
	if err != nil {
		return RequestView{}, err
	}
	return s.GetRequest(ctx, p, id)
}

// activateStage starts a stage: it resolves approvers now, fixes each step's required
// approvals, sets due dates for steps with escalation, and creates one task per approver.
func (s *Service) activateStage(ctx context.Context, q *db.Queries, d *directory, requestID, requester uuid.UUID,
	stage db.RequestStage, steps []db.RequestStep, def domain.StageDef, now time.Time) error {
	alloc := domain.AllocateStage(def, requester, d)
	for _, a := range alloc {
		if !a.Reachable() {
			// Can't happen with a seeded directory: reachability is checked at submission.
			return &Error{Code: CodeUnroutable, Status: http.StatusConflict,
				Detail: fmt.Sprintf("stage %q can no longer be routed: step %q has too few eligible approvers", def.Name, a.Name)}
		}
	}
	if err := q.UpdateRequestStage(ctx, db.UpdateRequestStageParams{ID: stage.ID, State: "active", ActivatedAt: &now}); err != nil {
		return err
	}
	if err := s.record(ctx, q, auditEvent{Action: "stage.activated", EntityType: "request_stage", EntityID: stage.ID,
		RequestID: &requestID, After: map[string]any{"stage": stage.Name}}); err != nil {
		return err
	}
	for j, step := range steps {
		a := alloc[j]
		var due *time.Time
		if esc := def.Steps[j].Escalation; esc != nil {
			due = ptr(now.Add(time.Duration(esc.AfterMinutes) * time.Minute))
		}
		if err := q.UpdateRequestStep(ctx, db.UpdateRequestStepParams{ID: step.ID, State: string(domain.StepActive),
			RequiredApprovals: int32(a.Required), DueAt: due}); err != nil {
			return err
		}
		for _, assignee := range a.Assignees {
			taskID := newID()
			if err := q.InsertTask(ctx, db.InsertTaskParams{ID: taskID, RequestID: requestID, RequestStepID: step.ID,
				AssigneeID: assignee, CreatedAt: now}); err != nil {
				return err
			}
			if err := s.record(ctx, q, auditEvent{Action: "task.created", EntityType: "task", EntityID: taskID,
				RequestID: &requestID, After: map[string]any{"step": step.Name, "assignee": d.ref(assignee)}}); err != nil {
				return err
			}
		}
	}
	return nil
}

// canView reports whether p may see the request: its requester, anyone who holds or held a
// task on it, their active delegates, and admins.
func (s *Service) canView(ctx context.Context, q *db.Queries, p Principal, r db.Request) (bool, error) {
	if p.Can(PermRequestsReadAll) || r.RequesterID == p.UserID {
		return true, nil
	}
	return q.IsInvolved(ctx, db.IsInvolvedParams{RequestID: r.ID, UserID: p.UserID, Now: s.Now()})
}

// visibleRequest loads a request, returning not_found if p may not see it.
func (s *Service) visibleRequest(ctx context.Context, q *db.Queries, p Principal, id uuid.UUID) (db.Request, error) {
	r, err := q.GetRequest(ctx, id)
	if err != nil {
		if store.IsNotFound(err) {
			return db.Request{}, notFound("request")
		}
		return db.Request{}, err
	}
	ok, err := s.canView(ctx, q, p, r)
	if err != nil {
		return db.Request{}, err
	}
	if !ok {
		return db.Request{}, notFound("request")
	}
	return r, nil
}

// GetRequest returns a request's full route, tasks and decisions.
func (s *Service) GetRequest(ctx context.Context, p Principal, id uuid.UUID) (RequestView, error) {
	q := s.store.Q(ctx)
	r, err := s.visibleRequest(ctx, q, p, id)
	if err != nil {
		return RequestView{}, err
	}
	return s.requestView(ctx, q, r)
}

func (s *Service) templateRef(ctx context.Context, q *db.Queries, versionID uuid.UUID) (TemplateRef, error) {
	v, err := q.GetVersion(ctx, versionID)
	if err != nil {
		return TemplateRef{}, err
	}
	t, err := q.GetTemplate(ctx, v.TemplateID)
	if err != nil {
		return TemplateRef{}, err
	}
	return TemplateRef{ID: t.ID, Key: t.Key, Name: t.Name, Version: int(v.Version)}, nil
}

func (s *Service) requestView(ctx context.Context, q *db.Queries, r db.Request) (RequestView, error) {
	d, err := loadDirectory(ctx, q)
	if err != nil {
		return RequestView{}, err
	}
	tref, err := s.templateRef(ctx, q, r.TemplateVersionID)
	if err != nil {
		return RequestView{}, err
	}
	lv, err := loadVersion(ctx, q, r.TemplateVersionID)
	if err != nil {
		return RequestView{}, err
	}
	stages, err := q.ListRequestStages(ctx, r.ID)
	if err != nil {
		return RequestView{}, err
	}
	steps, err := q.ListRequestSteps(ctx, r.ID)
	if err != nil {
		return RequestView{}, err
	}
	tasks, err := q.ListTasksByRequest(ctx, r.ID)
	if err != nil {
		return RequestView{}, err
	}
	decisions, err := q.ListDecisionsByRequest(ctx, r.ID)
	if err != nil {
		return RequestView{}, err
	}
	var values domain.Values
	_ = json.Unmarshal(r.Fields, &values)
	values, _ = domain.ValidateValues(lv.def.Fields, values)

	v := RequestView{ID: r.ID, Title: r.Title, State: r.State, Template: tref, Requester: d.ref(r.RequesterID),
		Fields: r.Fields, FieldsText: fieldsText(lv.def, values), SupersedesRequestID: r.SupersedesRequestID,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, CompletedAt: r.CompletedAt,
		WaitingOn: []UserRef{}, Stages: []StageView{}, Decisions: []DecisionView{}}

	now := s.Now()
	approvals := map[uuid.UUID]int{}
	taskStep := map[uuid.UUID]uuid.UUID{}
	for _, t := range tasks {
		taskStep[t.ID] = t.RequestStepID
		if t.State == "approved" {
			approvals[t.RequestStepID]++
		}
	}
	stageName, stepName := map[uuid.UUID]string{}, map[uuid.UUID]string{}
	for _, st := range stages {
		sv := StageView{ID: st.ID, Position: int(st.Position), Name: st.Name, State: st.State, SkipReason: st.SkipReason,
			ActivatedAt: st.ActivatedAt, CompletedAt: st.CompletedAt, Steps: []StepView{}}
		stageName[st.ID] = st.Name
		if st.State == "active" {
			v.CurrentStage = ptr(st.Name)
		}
		for _, sp := range steps {
			if sp.RequestStageID != st.ID {
				continue
			}
			stepName[sp.ID] = sp.Name
			stv := StepView{ID: sp.ID, Name: sp.Name, State: sp.State, RequiredApprovals: int(sp.RequiredApprovals),
				Approvals: approvals[sp.ID], DueAt: sp.DueAt, Tasks: []TaskRef{},
				Overdue: sp.State == string(domain.StepActive) && sp.DueAt != nil && now.After(*sp.DueAt)}
			for _, t := range tasks {
				if t.RequestStepID != sp.ID {
					continue
				}
				stv.Tasks = append(stv.Tasks, TaskRef{ID: t.ID, Assignee: d.ref(t.AssigneeID), State: t.State, CancelReason: t.CancelReason})
				if t.State == "open" {
					v.WaitingOn = append(v.WaitingOn, d.ref(t.AssigneeID))
				}
			}
			sv.Steps = append(sv.Steps, stv)
		}
		v.Stages = append(v.Stages, sv)
	}
	for _, dc := range decisions {
		stepID := taskStep[dc.TaskID]
		v.Decisions = append(v.Decisions, DecisionView{ID: dc.ID, TaskID: dc.TaskID, Stage: stageName[dc.RequestStageID],
			Step: stepName[stepID], Actor: d.ref(dc.ActorID), OnBehalfOf: d.refPtr(dc.OnBehalfOfID),
			Outcome: dc.Outcome, Comment: dc.Comment, CreatedAt: dc.CreatedAt})
	}
	sort.SliceStable(v.WaitingOn, func(i, j int) bool { return v.WaitingOn[i].Name < v.WaitingOn[j].Name })
	return v, nil
}

// RequestScope selects which requests ListRequests returns.
type RequestScope string

const (
	ScopeMine RequestScope = "mine"
	ScopeAll  RequestScope = "all"
)

// ListRequests lists the caller's own requests, or every request for admins.
func (s *Service) ListRequests(ctx context.Context, p Principal, scope RequestScope, state string, page Page) ([]RequestSummary, string, error) {
	limit, ct, cid, err := page.keyset()
	if err != nil {
		return nil, "", err
	}
	params := db.ListRequestsParams{Limit: limit, CursorTime: ct, CursorID: cid}
	switch scope {
	case ScopeAll:
		if err := require(p, PermRequestsReadAll); err != nil {
			return nil, "", err
		}
	case ScopeMine, "":
		params.RequesterID = &p.UserID
	default:
		return nil, "", invalid("scope", "invalid", "scope must be mine or all")
	}
	if state != "" {
		params.State = &state
	}
	q := s.store.Q(ctx)
	rows, err := q.ListRequests(ctx, params)
	if err != nil {
		return nil, "", err
	}
	rows, next := paginate(rows, limit, func(r db.Request) (time.Time, uuid.UUID) { return r.CreatedAt, r.ID })
	d, err := loadDirectory(ctx, q)
	if err != nil {
		return nil, "", err
	}
	out := make([]RequestSummary, 0, len(rows))
	refs := map[uuid.UUID]TemplateRef{}
	for _, r := range rows {
		tref, ok := refs[r.TemplateVersionID]
		if !ok {
			if tref, err = s.templateRef(ctx, q, r.TemplateVersionID); err != nil {
				return nil, "", err
			}
			refs[r.TemplateVersionID] = tref
		}
		out = append(out, RequestSummary{ID: r.ID, Title: r.Title, State: r.State, Template: tref,
			Requester: d.ref(r.RequesterID), Fields: r.Fields, CreatedAt: r.CreatedAt, CompletedAt: r.CompletedAt})
	}
	return out, next, nil
}

// WithdrawRequest lets the requester pull a pending request; open tasks are cancelled.
func (s *Service) WithdrawRequest(ctx context.Context, p Principal, id uuid.UUID) (RequestView, error) {
	err := s.store.InTx(ctx, func(q *db.Queries) error {
		r, err := q.LockRequest(ctx, id)
		if err != nil {
			if store.IsNotFound(err) {
				return notFound("request")
			}
			return err
		}
		if r.RequesterID != p.UserID {
			if ok, err := s.canView(ctx, q, p, r); err != nil || !ok {
				return notFound("request")
			}
			return forbidden("only the requester can withdraw a request")
		}
		if err := domain.CanWithdraw(domain.RequestState(r.State)); err != nil {
			return fromDomain(err)
		}
		return s.finish(ctx, q, r, domain.RequestWithdrawn, "withdrawn", &p.UserID, nil)
	})
	if err != nil {
		return RequestView{}, err
	}
	return s.GetRequest(ctx, p, id)
}

// finish ends a request: cancels open tasks and unfinished stages and steps, then records the
// final state. reason is the cancellation reason for open tasks.
func (s *Service) finish(ctx context.Context, q *db.Queries, r db.Request, state domain.RequestState, reason string,
	actor, onBehalfOf *uuid.UUID) error {
	now := s.Now()
	cancelled, err := q.CancelOpenTasksForRequest(ctx, db.CancelOpenTasksForRequestParams{RequestID: r.ID, CancelReason: &reason, ClosedAt: &now})
	if err != nil {
		return err
	}
	for _, tid := range cancelled {
		if err := s.record(ctx, q, auditEvent{Action: "task.cancelled", EntityType: "task", EntityID: tid,
			RequestID: &r.ID, After: map[string]any{"reason": reason}}); err != nil {
			return err
		}
	}
	if err := q.CancelUnfinishedSteps(ctx, r.ID); err != nil {
		return err
	}
	stages, err := q.ListRequestStages(ctx, r.ID)
	if err != nil {
		return err
	}
	for _, st := range stages {
		if st.State == "active" || st.State == "planned" {
			if err := q.UpdateRequestStage(ctx, db.UpdateRequestStageParams{ID: st.ID, State: "cancelled", CompletedAt: &now}); err != nil {
				return err
			}
		}
	}
	if err := q.UpdateRequestState(ctx, db.UpdateRequestStateParams{ID: r.ID, State: string(state), UpdatedAt: now, CompletedAt: &now}); err != nil {
		return err
	}
	action := "request.completed"
	if state == domain.RequestWithdrawn {
		action = "request.withdrawn"
	}
	return s.record(ctx, q, auditEvent{Actor: actor, OnBehalfOf: onBehalfOf, Action: action, EntityType: "request",
		EntityID: r.ID, RequestID: &r.ID, Before: map[string]any{"state": r.State}, After: map[string]any{"state": state}})
}

// AuditView is one audit event.
type AuditView struct {
	ID             int64           `json:"id"`
	OccurredAt     time.Time       `json:"occurred_at"`
	Actor          *UserRef        `json:"actor,omitempty"`
	OnBehalfOf     *UserRef        `json:"on_behalf_of,omitempty"`
	Source         string          `json:"source"`
	ConversationID *uuid.UUID      `json:"conversation_id,omitempty"`
	Action         string          `json:"action"`
	EntityType     string          `json:"entity_type"`
	EntityID       uuid.UUID       `json:"entity_id"`
	Before         json.RawMessage `json:"before,omitempty"`
	After          json.RawMessage `json:"after,omitempty"`
}

// RequestAudit returns a request's audit trail, oldest first.
func (s *Service) RequestAudit(ctx context.Context, p Principal, id uuid.UUID, page Page) ([]AuditView, string, error) {
	q := s.store.Q(ctx)
	if _, err := s.visibleRequest(ctx, q, p, id); err != nil {
		return nil, "", err
	}
	limit := page.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)
	var after *int64
	if page.Cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(page.Cursor)
		n, err2 := strconv.ParseInt(string(raw), 10, 64)
		if err != nil || err2 != nil {
			return nil, "", invalid("cursor", "invalid", "invalid cursor")
		}
		after = &n
	}
	rows, err := q.ListAuditByRequest(ctx, db.ListAuditByRequestParams{RequestID: &id, AfterID: after, Limit: int32(limit + 1)})
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(rows[len(rows)-1].ID, 10)))
	}
	d, err := loadDirectory(ctx, q)
	if err != nil {
		return nil, "", err
	}
	out := make([]AuditView, len(rows))
	for i, a := range rows {
		out[i] = AuditView{ID: a.ID, OccurredAt: a.OccurredAt, Actor: d.refPtr(a.ActorID), OnBehalfOf: d.refPtr(a.OnBehalfOfID),
			Source: a.Source, ConversationID: a.ConversationID, Action: a.Action, EntityType: a.EntityType,
			EntityID: a.EntityID, Before: a.Before, After: a.After}
	}
	return out, next, nil
}

// PrepareWithdraw checks the caller could withdraw the request now, without doing it.
func (s *Service) PrepareWithdraw(ctx context.Context, p Principal, id uuid.UUID) (RequestView, error) {
	q := s.store.Q(ctx)
	r, err := s.visibleRequest(ctx, q, p, id)
	if err != nil {
		return RequestView{}, err
	}
	if r.RequesterID != p.UserID {
		return RequestView{}, forbidden("only the requester can withdraw a request")
	}
	if err := domain.CanWithdraw(domain.RequestState(r.State)); err != nil {
		return RequestView{}, fromDomain(err)
	}
	return s.requestView(ctx, q, r)
}
