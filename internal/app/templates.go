package app

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cn505240/ascend/internal/domain"
	"github.com/cn505240/ascend/internal/store"
	"github.com/cn505240/ascend/internal/store/db"
)

// TemplateInput creates a template (version 1).
type TemplateInput struct {
	Key         string             `json:"key"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Definition  domain.TemplateDef `json:"definition"`
}

// TemplateSummary is a template in a list.
type TemplateSummary struct {
	ID             uuid.UUID `json:"id"`
	Key            string    `json:"key"`
	Name           string    `json:"name"`
	Description    string    `json:"description"`
	Active         bool      `json:"active"`
	CurrentVersion int       `json:"current_version"`
	CreatedAt      time.Time `json:"created_at"`
}

// VersionView is one immutable template version.
type VersionView struct {
	ID         uuid.UUID          `json:"id"`
	Version    int                `json:"version"`
	Current    bool               `json:"current"`
	CreatedAt  time.Time          `json:"created_at"`
	CreatedBy  UserRef            `json:"created_by"`
	Definition domain.TemplateDef `json:"definition"`
	// Route describes the stages in plain English.
	Route []string `json:"route"`
}

// VersionSummary is a version in a template's history.
type VersionSummary struct {
	Version   int       `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	Current   bool      `json:"current"`
}

// TemplateView is a template with its current version and history.
type TemplateView struct {
	TemplateSummary
	CurrentVersionDetail VersionView      `json:"current"`
	Versions             []VersionSummary `json:"versions"`
}

// TemplatePreview is a validated, not-yet-created template, for confirmation.
type TemplatePreview struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Currency    string   `json:"currency"`
	Fields      []string `json:"fields"`
	Route       []string `json:"route"`
}

var templateKeyRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

// PreviewTemplate validates a new template without creating it.
func (s *Service) PreviewTemplate(ctx context.Context, p Principal, in TemplateInput) (TemplatePreview, error) {
	if err := require(p, PermTemplatesWrite); err != nil {
		return TemplatePreview{}, err
	}
	q := s.store.Q(ctx)
	d, err := loadDirectory(ctx, q)
	if err != nil {
		return TemplatePreview{}, err
	}
	if err := s.validateTemplateInput(ctx, q, d, in); err != nil {
		return TemplatePreview{}, err
	}
	return previewOf(in, d), nil
}

func previewOf(in TemplateInput, d *directory) TemplatePreview {
	pv := TemplatePreview{Key: in.Key, Name: in.Name, Description: in.Description,
		Currency: in.Definition.Currency, Route: describeRoute(in.Definition, d)}
	for _, f := range in.Definition.Fields {
		s := fmt.Sprintf("%s (%s", f.Label, f.Type)
		if f.Required {
			s += ", required"
		}
		if len(f.Options) > 0 {
			s += ": " + strings.Join(f.Options, ", ")
		}
		pv.Fields = append(pv.Fields, s+")")
	}
	return pv
}

func (s *Service) validateTemplateInput(ctx context.Context, q *db.Queries, d *directory, in TemplateInput) error {
	if !templateKeyRE.MatchString(in.Key) {
		return invalid("key", "invalid", "key must be 2-63 lowercase letters, digits or hyphens")
	}
	if strings.TrimSpace(in.Name) == "" {
		return invalid("name", "required", "name is required")
	}
	exists, err := q.TemplateKeyExists(ctx, in.Key)
	if err != nil {
		return err
	}
	if exists {
		return invalid("key", "duplicate", "a template with key %q already exists", in.Key)
	}
	return fromDomain(domain.ValidateTemplate(in.Definition, d))
}

// CreateTemplate creates a template and its first version.
func (s *Service) CreateTemplate(ctx context.Context, p Principal, in TemplateInput) (TemplateView, error) {
	if err := require(p, PermTemplatesWrite); err != nil {
		return TemplateView{}, err
	}
	id := newID()
	err := s.store.InTx(ctx, func(q *db.Queries) error {
		d, err := loadDirectory(ctx, q)
		if err != nil {
			return err
		}
		if err := s.validateTemplateInput(ctx, q, d, in); err != nil {
			return err
		}
		now := s.Now()
		if err := q.InsertTemplate(ctx, db.InsertTemplateParams{ID: id, Key: in.Key, Name: in.Name,
			Description: in.Description, CreatedBy: p.UserID, CreatedAt: now}); err != nil {
			if store.ConstraintName(err) == "workflow_templates_key_key" {
				return invalid("key", "duplicate", "a template with key %q already exists", in.Key)
			}
			return err
		}
		versionID, err := insertVersion(ctx, q, id, 1, in.Definition, p.UserID, now)
		if err != nil {
			return err
		}
		return s.record(ctx, q, auditEvent{Actor: &p.UserID, Action: "template.created", EntityType: "workflow_template",
			EntityID: id, After: map[string]any{"key": in.Key, "name": in.Name, "version_id": versionID, "definition": in.Definition}})
	})
	if err != nil {
		return TemplateView{}, err
	}
	return s.GetTemplate(ctx, p, id)
}

// CreateVersion adds a new version to a template; it becomes current immediately. Requests
// already in flight stay on the version they started with.
func (s *Service) CreateVersion(ctx context.Context, p Principal, templateID uuid.UUID, def domain.TemplateDef) (TemplateView, error) {
	if err := require(p, PermTemplatesWrite); err != nil {
		return TemplateView{}, err
	}
	err := s.store.InTx(ctx, func(q *db.Queries) error {
		if _, err := q.GetTemplateForUpdate(ctx, templateID); err != nil {
			if store.IsNotFound(err) {
				return notFound("template")
			}
			return err
		}
		d, err := loadDirectory(ctx, q)
		if err != nil {
			return err
		}
		if err := fromDomain(domain.ValidateTemplate(def, d)); err != nil {
			return err
		}
		cur, err := q.GetCurrentVersion(ctx, templateID)
		if err != nil {
			return err
		}
		now := s.Now()
		if err := q.SupersedeCurrentVersion(ctx, db.SupersedeCurrentVersionParams{TemplateID: templateID, SupersededAt: &now}); err != nil {
			return err
		}
		versionID, err := insertVersion(ctx, q, templateID, int(cur.Version)+1, def, p.UserID, now)
		if err != nil {
			return err
		}
		return s.record(ctx, q, auditEvent{Actor: &p.UserID, Action: "template.version_created", EntityType: "workflow_template",
			EntityID: templateID, Before: map[string]any{"version": cur.Version},
			After: map[string]any{"version": cur.Version + 1, "version_id": versionID, "definition": def}})
	})
	if err != nil {
		return TemplateView{}, err
	}
	return s.GetTemplate(ctx, p, templateID)
}

// SetTemplateActive deactivates (or reactivates) a template. In-flight requests continue.
func (s *Service) SetTemplateActive(ctx context.Context, p Principal, templateID uuid.UUID, active bool) (TemplateView, error) {
	if err := require(p, PermTemplatesWrite); err != nil {
		return TemplateView{}, err
	}
	err := s.store.InTx(ctx, func(q *db.Queries) error {
		t, err := q.GetTemplateForUpdate(ctx, templateID)
		if err != nil {
			if store.IsNotFound(err) {
				return notFound("template")
			}
			return err
		}
		if t.Active == active {
			return nil
		}
		if err := q.SetTemplateActive(ctx, db.SetTemplateActiveParams{ID: templateID, Active: active}); err != nil {
			return err
		}
		action := "template.deactivated"
		if active {
			action = "template.activated"
		}
		return s.record(ctx, q, auditEvent{Actor: &p.UserID, Action: action, EntityType: "workflow_template",
			EntityID: templateID, Before: map[string]any{"active": t.Active}, After: map[string]any{"active": active}})
	})
	if err != nil {
		return TemplateView{}, err
	}
	return s.GetTemplate(ctx, p, templateID)
}

// ListTemplates lists templates, newest first. Only active ones unless includeInactive.
func (s *Service) ListTemplates(ctx context.Context, p Principal, includeInactive bool, page Page) ([]TemplateSummary, string, error) {
	if err := require(p, PermTemplatesRead); err != nil {
		return nil, "", err
	}
	limit, ct, cid, err := page.keyset()
	if err != nil {
		return nil, "", err
	}
	params := db.ListTemplatesParams{Limit: limit, CursorTime: ct, CursorID: cid}
	if !includeInactive {
		params.Active = ptr(true)
	}
	q := s.store.Q(ctx)
	rows, err := q.ListTemplates(ctx, params)
	if err != nil {
		return nil, "", err
	}
	rows, next := paginate(rows, limit, func(t db.WorkflowTemplate) (time.Time, uuid.UUID) { return t.CreatedAt, t.ID })
	out := make([]TemplateSummary, 0, len(rows))
	for _, t := range rows {
		cur, err := q.GetCurrentVersion(ctx, t.ID)
		if err != nil {
			return nil, "", err
		}
		out = append(out, summaryOf(t, cur))
	}
	return out, next, nil
}

func summaryOf(t db.WorkflowTemplate, cur db.WorkflowTemplateVersion) TemplateSummary {
	return TemplateSummary{ID: t.ID, Key: t.Key, Name: t.Name, Description: t.Description,
		Active: t.Active, CurrentVersion: int(cur.Version), CreatedAt: t.CreatedAt}
}

// GetTemplate returns a template with its current version and version history.
func (s *Service) GetTemplate(ctx context.Context, p Principal, id uuid.UUID) (TemplateView, error) {
	if err := require(p, PermTemplatesRead); err != nil {
		return TemplateView{}, err
	}
	q := s.store.Q(ctx)
	t, err := q.GetTemplate(ctx, id)
	if err != nil {
		if store.IsNotFound(err) {
			return TemplateView{}, notFound("template")
		}
		return TemplateView{}, err
	}
	versions, err := q.ListVersions(ctx, id)
	if err != nil {
		return TemplateView{}, err
	}
	d, err := loadDirectory(ctx, q)
	if err != nil {
		return TemplateView{}, err
	}
	view := TemplateView{Versions: []VersionSummary{}}
	for _, v := range versions {
		view.Versions = append(view.Versions, VersionSummary{Version: int(v.Version), CreatedAt: v.CreatedAt, Current: v.SupersededAt == nil})
		if v.SupersededAt == nil {
			view.TemplateSummary = summaryOf(t, v)
			if view.CurrentVersionDetail, err = versionView(ctx, q, d, v); err != nil {
				return TemplateView{}, err
			}
		}
	}
	return view, nil
}

// GetVersion returns one version of a template by number.
func (s *Service) GetVersion(ctx context.Context, p Principal, templateID uuid.UUID, version int) (VersionView, error) {
	if err := require(p, PermTemplatesRead); err != nil {
		return VersionView{}, err
	}
	q := s.store.Q(ctx)
	v, err := q.GetVersionByNumber(ctx, db.GetVersionByNumberParams{TemplateID: templateID, Version: int32(version)})
	if err != nil {
		if store.IsNotFound(err) {
			return VersionView{}, notFound("template version")
		}
		return VersionView{}, err
	}
	d, err := loadDirectory(ctx, q)
	if err != nil {
		return VersionView{}, err
	}
	return versionView(ctx, q, d, v)
}

func versionView(ctx context.Context, q *db.Queries, d *directory, v db.WorkflowTemplateVersion) (VersionView, error) {
	ld, err := loadVersion(ctx, q, v.ID)
	if err != nil {
		return VersionView{}, err
	}
	return VersionView{ID: v.ID, Version: int(v.Version), Current: v.SupersededAt == nil, CreatedAt: v.CreatedAt,
		CreatedBy: d.ref(v.CreatedBy), Definition: ld.def, Route: describeRoute(ld.def, d)}, nil
}

// loadedVersion is a version's definition with the row IDs of its stages and steps, aligned by
// index with def.Stages and def.Stages[i].Steps.
type loadedVersion struct {
	version  db.WorkflowTemplateVersion
	def      domain.TemplateDef
	stageIDs []uuid.UUID
	stepIDs  [][]uuid.UUID
}

func insertVersion(ctx context.Context, q *db.Queries, templateID uuid.UUID, number int, def domain.TemplateDef, by uuid.UUID, now time.Time) (uuid.UUID, error) {
	versionID := newID()
	fields, err := json.Marshal(def.Fields)
	if err != nil {
		return uuid.Nil, err
	}
	if err := q.InsertTemplateVersion(ctx, db.InsertTemplateVersionParams{ID: versionID, TemplateID: templateID,
		Version: int32(number), Currency: def.Currency, Fields: fields, CreatedBy: by, CreatedAt: now}); err != nil {
		return uuid.Nil, err
	}
	for i, st := range def.Stages {
		stageID := newID()
		var cond json.RawMessage
		if st.Condition != nil {
			if cond, err = json.Marshal(st.Condition); err != nil {
				return uuid.Nil, err
			}
		}
		if err := q.InsertTemplateStage(ctx, db.InsertTemplateStageParams{ID: stageID, VersionID: versionID,
			Position: int32(i), Name: st.Name, Condition: cond}); err != nil {
			return uuid.Nil, err
		}
		for j, sp := range st.Steps {
			params := db.InsertTemplateStepParams{ID: newID(), StageID: stageID, Position: int32(j), Name: sp.Name,
				ApproverType: string(sp.Approver.Type), ApprovalRule: string(sp.Rule)}
			if sp.Approver.Type == domain.ApproverUser {
				params.ApproverUserID = ptr(sp.Approver.ID)
			} else {
				params.ApproverGroupID = ptr(sp.Approver.ID)
			}
			if sp.Rule == domain.RuleCount {
				params.ApprovalCount = ptr(int32(sp.Count))
			}
			if esc := sp.Escalation; esc != nil {
				params.EscalateAfterMinutes = ptr(int32(esc.AfterMinutes))
				params.EscalateToType = ptr(string(esc.To.Type))
				if esc.To.Type == domain.ApproverUser {
					params.EscalateToUserID = ptr(esc.To.ID)
				} else {
					params.EscalateToGroupID = ptr(esc.To.ID)
				}
			}
			if err := q.InsertTemplateStep(ctx, params); err != nil {
				return uuid.Nil, err
			}
		}
	}
	return versionID, nil
}

func loadVersion(ctx context.Context, q *db.Queries, versionID uuid.UUID) (loadedVersion, error) {
	v, err := q.GetVersion(ctx, versionID)
	if err != nil {
		return loadedVersion{}, err
	}
	lv := loadedVersion{version: v, def: domain.TemplateDef{Currency: v.Currency}}
	if err := json.Unmarshal(v.Fields, &lv.def.Fields); err != nil {
		return loadedVersion{}, err
	}
	stages, err := q.ListTemplateStages(ctx, versionID)
	if err != nil {
		return loadedVersion{}, err
	}
	steps, err := q.ListTemplateSteps(ctx, versionID)
	if err != nil {
		return loadedVersion{}, err
	}
	index := map[uuid.UUID]int{}
	for i, st := range stages {
		sd := domain.StageDef{Name: st.Name}
		if st.Condition != nil {
			sd.Condition = &domain.Condition{}
			if err := json.Unmarshal(st.Condition, sd.Condition); err != nil {
				return loadedVersion{}, err
			}
		}
		lv.def.Stages = append(lv.def.Stages, sd)
		lv.stageIDs = append(lv.stageIDs, st.ID)
		lv.stepIDs = append(lv.stepIDs, nil)
		index[st.ID] = i
	}
	for _, sp := range steps {
		i := index[sp.StageID]
		step := domain.StepDef{Name: sp.Name, Rule: domain.Rule(sp.ApprovalRule),
			Approver: approverOf(sp.ApproverType, sp.ApproverUserID, sp.ApproverGroupID)}
		if sp.ApprovalCount != nil {
			step.Count = int(*sp.ApprovalCount)
		}
		if sp.EscalateAfterMinutes != nil && sp.EscalateToType != nil {
			step.Escalation = &domain.Escalation{AfterMinutes: int(*sp.EscalateAfterMinutes),
				To: approverOf(*sp.EscalateToType, sp.EscalateToUserID, sp.EscalateToGroupID)}
		}
		lv.def.Stages[i].Steps = append(lv.def.Stages[i].Steps, step)
		lv.stepIDs[i] = append(lv.stepIDs[i], sp.ID)
	}
	return lv, nil
}

func approverOf(typ string, userID, groupID *uuid.UUID) domain.Approver {
	if typ == string(domain.ApproverUser) && userID != nil {
		return domain.Approver{Type: domain.ApproverUser, ID: *userID}
	}
	if groupID != nil {
		return domain.Approver{Type: domain.ApproverGroup, ID: *groupID}
	}
	return domain.Approver{Type: domain.ApproverType(typ)}
}

// describeRoute renders a definition's stages, e.g.
// "2. Finance and Legal, when Amount > $10,000.00: Finance (2 of Finance) and Legal (any of Legal), in parallel".
func describeRoute(def domain.TemplateDef, d domain.Directory) []string {
	out := make([]string, len(def.Stages))
	for i, st := range def.Stages {
		s := fmt.Sprintf("%d. %s", i+1, st.Name)
		if st.Condition != nil {
			s += ", when " + st.Condition.Render(def.Fields, def.Currency)
		}
		steps := make([]string, len(st.Steps))
		for j, sp := range st.Steps {
			steps[j] = fmt.Sprintf("%s (%s)", sp.Name, describeApprover(sp, d))
		}
		s += ": " + strings.Join(steps, " and ")
		if len(st.Steps) > 1 {
			s += ", in parallel"
		}
		out[i] = s
	}
	return out
}

func describeApprover(sp domain.StepDef, d domain.Directory) string {
	name := domain.ApproverName(sp.Approver, d)
	if sp.Approver.Type == domain.ApproverUser {
		return name
	}
	switch sp.Rule {
	case domain.RuleCount:
		return fmt.Sprintf("%d of %s", sp.Count, name)
	case domain.RuleAll:
		return "all of " + name
	}
	return "any of " + name
}
