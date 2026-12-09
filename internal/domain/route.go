package domain

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// StepAllocation is who gets a task for a step, and how many approvals it needs.
type StepAllocation struct {
	Name      string
	Required  int
	Assignees []uuid.UUID
}

// Reachable reports whether the step can still collect its required approvals.
func (a StepAllocation) Reachable() bool {
	return a.Required >= 1 && len(a.Assignees) >= a.Required
}

// AllocateStage resolves a stage's approvers into tasks. It excludes the requester and gives a
// person eligible for several steps one task only, for the first step in stage order. The 'all'
// rule is fixed to the number of eligible members at this moment.
func AllocateStage(stage StageDef, requester uuid.UUID, dir Directory) []StepAllocation {
	assigned := map[uuid.UUID]bool{}
	out := make([]StepAllocation, len(stage.Steps))
	for i, step := range stage.Steps {
		var assignees []uuid.UUID
		for _, id := range resolve(step.Approver, dir) {
			if id == requester || assigned[id] {
				continue
			}
			assigned[id] = true
			assignees = append(assignees, id)
		}
		required := 1
		switch step.Rule {
		case RuleCount:
			required = step.Count
		case RuleAll:
			required = len(assignees)
		}
		out[i] = StepAllocation{Name: step.Name, Required: required, Assignees: assignees}
	}
	return out
}

func resolve(a Approver, dir Directory) []uuid.UUID {
	switch a.Type {
	case ApproverUser:
		if u, ok := dir.User(a.ID); ok && u.Active {
			return []uuid.UUID{u.ID}
		}
	case ApproverGroup:
		g, ok := dir.Group(a.ID)
		if !ok {
			return nil
		}
		var ids []uuid.UUID
		for _, id := range g.Members {
			if u, ok := dir.User(id); ok && u.Active {
				ids = append(ids, id)
			}
		}
		return ids
	}
	return nil
}

// PlannedStage is one stage of a request's route as decided at submission.
type PlannedStage struct {
	Name       string
	Skipped    bool
	SkipReason string
	Steps      []StepAllocation
}

// Plan is the full route for a request: every stage, skipped or not, in order.
type Plan struct {
	Stages []PlannedStage
}

// FirstActive returns the index of the first stage that isn't skipped, or -1 if all are.
func (p Plan) FirstActive() int {
	return p.NextActive(-1)
}

// NextActive returns the index of the first non-skipped stage after i, or -1.
func (p Plan) NextActive(i int) int {
	for j := i + 1; j < len(p.Stages); j++ {
		if !p.Stages[j].Skipped {
			return j
		}
	}
	return -1
}

// UnroutableStep explains why a step can't reach its required approvals.
type UnroutableStep struct {
	Stage  string `json:"stage"`
	Step   string `json:"step"`
	Reason string `json:"reason"`
}

// UnroutableError means a request can't be routed: some step can never be approved.
type UnroutableError struct {
	Steps []UnroutableStep
}

func (e *UnroutableError) Error() string {
	parts := make([]string, len(e.Steps))
	for i, s := range e.Steps {
		parts[i] = fmt.Sprintf("%s / %s: %s", s.Stage, s.Step, s.Reason)
	}
	return "request can't be routed: " + strings.Join(parts, "; ")
}

// PlanRoute evaluates every stage's condition and allocates the stages that apply. Conditions
// are evaluated once, here, and the result is frozen for the life of the request.
func PlanRoute(def TemplateDef, values Values, requester uuid.UUID, dir Directory) (Plan, error) {
	var plan Plan
	var unroutable []UnroutableStep
	for _, stage := range def.Stages {
		ps := PlannedStage{Name: stage.Name}
		if stage.Condition != nil && !stage.Condition.Evaluate(values) {
			ps.Skipped = true
			ps.SkipReason = "condition not met: " + stage.Condition.Render(def.Fields, def.Currency)
			plan.Stages = append(plan.Stages, ps)
			continue
		}
		ps.Steps = AllocateStage(stage, requester, dir)
		for _, a := range ps.Steps {
			if !a.Reachable() {
				unroutable = append(unroutable, UnroutableStep{
					Stage:  stage.Name,
					Step:   a.Name,
					Reason: fmt.Sprintf("needs %d approval(s) but has %d eligible approver(s) (requesters can't approve their own requests)", max(a.Required, 1), len(a.Assignees)),
				})
			}
		}
		plan.Stages = append(plan.Stages, ps)
	}
	if len(unroutable) > 0 {
		return Plan{}, &UnroutableError{Steps: unroutable}
	}
	return plan, nil
}
