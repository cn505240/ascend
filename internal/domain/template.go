package domain

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// ApproverType says whether an approver is a specific user or a group.
type ApproverType string

const (
	ApproverUser  ApproverType = "user"
	ApproverGroup ApproverType = "group"
)

// Rule says how many approvals a step needs.
type Rule string

const (
	RuleAny   Rule = "any"   // one approval
	RuleCount Rule = "count" // N approvals
	RuleAll   Rule = "all"   // every eligible member, fixed when the stage starts
)

// Approver names who approves a step.
type Approver struct {
	Type ApproverType `json:"type"`
	ID   uuid.UUID    `json:"id"`
}

// Escalation is stored and validated, and marks overdue tasks; nothing escalates automatically.
type Escalation struct {
	AfterMinutes int      `json:"after_minutes"`
	To           Approver `json:"to"`
}

// StepDef is one parallel step within a stage.
type StepDef struct {
	Name       string      `json:"name"`
	Approver   Approver    `json:"approver"`
	Rule       Rule        `json:"rule"`
	Count      int         `json:"count,omitempty"`
	Escalation *Escalation `json:"escalation,omitempty"`
}

// StageDef is one sequential stage: an optional condition and one or more parallel steps.
type StageDef struct {
	Name      string     `json:"name"`
	Condition *Condition `json:"condition,omitempty"`
	Steps     []StepDef  `json:"steps"`
}

// TemplateDef is the content of one template version.
type TemplateDef struct {
	Currency string      `json:"currency"`
	Fields   []FieldDecl `json:"fields"`
	Stages   []StageDef  `json:"stages"`
}

// User is a directory entry as the engine sees it.
type User struct {
	ID     uuid.UUID
	Name   string
	Active bool
}

// Group is a directory group with its member IDs.
type Group struct {
	ID      uuid.UUID
	Name    string
	Members []uuid.UUID
}

// Directory is the engine's read-only view of users and groups.
type Directory interface {
	User(id uuid.UUID) (User, bool)
	Group(id uuid.UUID) (Group, bool)
}

var currencyRE = regexp.MustCompile(`^[A-Z]{3}$`)

// ValidateTemplate checks a template definition and returns every problem found.
func ValidateTemplate(def TemplateDef, dir Directory) error {
	var e errs
	if !currencyRE.MatchString(def.Currency) {
		e.add("currency", "invalid", "currency must be a three-letter ISO code such as USD")
	}
	validateFieldDecls(def.Fields, &e)
	if len(def.Stages) == 0 {
		e.add("stages", "required", "a workflow needs at least one stage")
	}
	stageNames := map[string]bool{}
	for i, st := range def.Stages {
		p := fmt.Sprintf("stages[%d]", i)
		if strings.TrimSpace(st.Name) == "" {
			e.add(p+".name", "required", "stage name is required")
		} else if stageNames[st.Name] {
			e.add(p+".name", "duplicate", "stage name %q is used twice", st.Name)
		}
		stageNames[st.Name] = true
		if st.Condition != nil {
			validateCondition(*st.Condition, def.Fields, p+".condition", &e)
		}
		if len(st.Steps) == 0 {
			e.add(p+".steps", "required", "a stage needs at least one step")
		}
		stepNames := map[string]bool{}
		for j, sp := range st.Steps {
			sp2 := fmt.Sprintf("%s.steps[%d]", p, j)
			if strings.TrimSpace(sp.Name) == "" {
				e.add(sp2+".name", "required", "step name is required")
			} else if stepNames[sp.Name] {
				e.add(sp2+".name", "duplicate", "step name %q is used twice in this stage", sp.Name)
			}
			stepNames[sp.Name] = true
			validateApprover(sp.Approver, dir, sp2+".approver", &e)
			switch sp.Rule {
			case RuleAny, RuleAll:
				if sp.Count != 0 {
					e.add(sp2+".count", "invalid", "count is only used with the count rule")
				}
			case RuleCount:
				if sp.Count < 1 {
					e.add(sp2+".count", "invalid", "count must be at least 1")
				}
			default:
				e.add(sp2+".rule", "invalid", "rule must be one of any, count, all")
			}
			if sp.Approver.Type == ApproverUser && sp.Rule != RuleAny {
				e.add(sp2+".rule", "invalid", "a user approver must use the any rule")
			}
			if sp.Escalation != nil {
				if sp.Escalation.AfterMinutes <= 0 {
					e.add(sp2+".escalation.after_minutes", "invalid", "after_minutes must be positive")
				}
				validateApprover(sp.Escalation.To, dir, sp2+".escalation.to", &e)
			}
		}
	}
	return e.err()
}

func validateApprover(a Approver, dir Directory, path string, e *errs) {
	switch a.Type {
	case ApproverUser:
		if u, ok := dir.User(a.ID); !ok || !u.Active {
			e.add(path+".id", "not_found", "no active user with id %s", a.ID)
		}
	case ApproverGroup:
		if _, ok := dir.Group(a.ID); !ok {
			e.add(path+".id", "not_found", "no group with id %s", a.ID)
		}
	default:
		e.add(path+".type", "invalid", "approver type must be user or group")
	}
}

// ApproverName returns a display name for an approver.
func ApproverName(a Approver, dir Directory) string {
	switch a.Type {
	case ApproverUser:
		if u, ok := dir.User(a.ID); ok {
			return u.Name
		}
	case ApproverGroup:
		if g, ok := dir.Group(a.ID); ok {
			return g.Name
		}
	}
	return a.ID.String()
}
