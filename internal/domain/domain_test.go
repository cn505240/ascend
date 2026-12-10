package domain_test

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cn505240/ascend/internal/domain"
)

type fakeDir struct {
	users  map[uuid.UUID]domain.User
	groups map[uuid.UUID]domain.Group
}

func (d fakeDir) User(id uuid.UUID) (domain.User, bool)   { u, ok := d.users[id]; return u, ok }
func (d fakeDir) Group(id uuid.UUID) (domain.Group, bool) { g, ok := d.groups[id]; return g, ok }

type fixture struct {
	dir                                fakeDir
	sarah, bob, mia, frank, fiona, leo uuid.UUID
	inactive                           uuid.UUID
	managers, finance, legal, empty    uuid.UUID
}

func newFixture() fixture {
	f := fixture{
		sarah: uuid.New(), bob: uuid.New(), mia: uuid.New(), frank: uuid.New(), fiona: uuid.New(),
		leo: uuid.New(), inactive: uuid.New(),
		managers: uuid.New(), finance: uuid.New(), legal: uuid.New(), empty: uuid.New(),
	}
	f.dir = fakeDir{users: map[uuid.UUID]domain.User{}, groups: map[uuid.UUID]domain.Group{}}
	for id, name := range map[uuid.UUID]string{f.sarah: "Sarah", f.bob: "Bob", f.mia: "Mia", f.frank: "Frank", f.fiona: "Fiona", f.leo: "Leo"} {
		f.dir.users[id] = domain.User{ID: id, Name: name, Active: true}
	}
	f.dir.users[f.inactive] = domain.User{ID: f.inactive, Name: "Gone", Active: false}
	f.dir.groups[f.managers] = domain.Group{ID: f.managers, Name: "Managers", Members: []uuid.UUID{f.bob, f.mia}}
	f.dir.groups[f.finance] = domain.Group{ID: f.finance, Name: "Finance", Members: []uuid.UUID{f.frank, f.fiona, f.bob, f.inactive}}
	f.dir.groups[f.legal] = domain.Group{ID: f.legal, Name: "Legal", Members: []uuid.UUID{f.leo}}
	f.dir.groups[f.empty] = domain.Group{ID: f.empty, Name: "Empty"}
	return f
}

func group(id uuid.UUID) domain.Approver { return domain.Approver{Type: domain.ApproverGroup, ID: id} }
func user(id uuid.UUID) domain.Approver  { return domain.Approver{Type: domain.ApproverUser, ID: id} }

var purchaseFields = []domain.FieldDecl{
	{Name: "amount", Label: "Amount", Type: domain.FieldMoney, Required: true},
	{Name: "category", Label: "Category", Type: domain.FieldEnum, Required: true, Options: []string{"hardware", "software", "services"}},
	{Name: "justification", Label: "Justification", Type: domain.FieldString},
	{Name: "quantity", Label: "Quantity", Type: domain.FieldNumber},
	{Name: "urgent", Label: "Urgent", Type: domain.FieldBoolean},
}

func over(minor int64) *domain.Condition {
	return &domain.Condition{Field: "amount", Op: "gt", Value: float64(minor)}
}

func (f fixture) purchase() domain.TemplateDef {
	return domain.TemplateDef{
		Currency: "USD",
		Fields:   purchaseFields,
		Stages: []domain.StageDef{
			{Name: "Manager", Steps: []domain.StepDef{{Name: "Manager", Approver: group(f.managers), Rule: domain.RuleAny}}},
			{Name: "Finance and Legal", Condition: over(1_000_000), Steps: []domain.StepDef{
				{Name: "Finance", Approver: group(f.finance), Rule: domain.RuleCount, Count: 2},
				{Name: "Legal", Approver: group(f.legal), Rule: domain.RuleAny},
			}},
			{Name: "VP", Condition: over(5_000_000), Steps: []domain.StepDef{{Name: "VP", Approver: user(f.leo), Rule: domain.RuleAny}}},
		},
	}
}

func decodeJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(s), &m))
	return m
}

func codes(err error) map[string]string {
	out := map[string]string{}
	var ve *domain.ValidationError
	if e, ok := err.(*domain.ValidationError); ok {
		ve = e
		for _, fe := range ve.Errors {
			out[fe.Path] = fe.Code
		}
	}
	return out
}

func TestValidateValues(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    domain.Values
		wantErr map[string]string
	}{
		{
			name: "normalises valid values",
			raw:  `{"amount": 500000, "category": "hardware", "quantity": 2.5, "urgent": true, "justification": "old laptop died"}`,
			want: domain.Values{"amount": int64(500000), "category": "hardware", "quantity": 2.5, "urgent": true, "justification": "old laptop died"},
		},
		{
			name:    "missing required fields",
			raw:     `{}`,
			wantErr: map[string]string{"fields.amount": "required", "fields.category": "required"},
		},
		{
			name:    "unknown field",
			raw:     `{"amount": 1, "category": "hardware", "colour": "red"}`,
			wantErr: map[string]string{"fields.colour": "unknown_field"},
		},
		{
			name:    "money must be whole minor units",
			raw:     `{"amount": 10.5, "category": "hardware"}`,
			wantErr: map[string]string{"fields.amount": "invalid"},
		},
		{
			name:    "money must not be negative",
			raw:     `{"amount": -100, "category": "hardware"}`,
			wantErr: map[string]string{"fields.amount": "invalid"},
		},
		{
			name:    "enum must be a declared option",
			raw:     `{"amount": 1, "category": "food"}`,
			wantErr: map[string]string{"fields.category": "invalid"},
		},
		{
			name:    "wrong scalar types",
			raw:     `{"amount": "100", "category": "hardware", "quantity": "two", "urgent": "yes", "justification": 4}`,
			wantErr: map[string]string{"fields.amount": "invalid", "fields.quantity": "invalid", "fields.urgent": "invalid", "fields.justification": "invalid"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := domain.ValidateValues(purchaseFields, decodeJSON(t, tt.raw))
			if tt.wantErr != nil {
				assert.Equal(t, tt.wantErr, codes(err))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestConditionEvaluate(t *testing.T) {
	values := domain.Values{"amount": int64(1_200_000), "category": "hardware", "urgent": false}
	tests := []struct {
		name string
		cond string
		want bool
	}{
		{"gt true", `{"field":"amount","op":"gt","value":1000000}`, true},
		{"gt false at boundary", `{"field":"amount","op":"gt","value":1200000}`, false},
		{"gte at boundary", `{"field":"amount","op":"gte","value":1200000}`, true},
		{"lt", `{"field":"amount","op":"lt","value":1000000}`, false},
		{"lte", `{"field":"amount","op":"lte","value":1200000}`, true},
		{"eq string", `{"field":"category","op":"eq","value":"hardware"}`, true},
		{"ne string", `{"field":"category","op":"ne","value":"hardware"}`, false},
		{"eq bool", `{"field":"urgent","op":"eq","value":false}`, true},
		{"in", `{"field":"category","op":"in","value":["software","hardware"]}`, true},
		{"not in", `{"field":"category","op":"in","value":["software"]}`, false},
		{"all", `{"all":[{"field":"amount","op":"gt","value":1},{"field":"category","op":"eq","value":"hardware"}]}`, true},
		{"all short-circuits false", `{"all":[{"field":"amount","op":"gt","value":1},{"field":"category","op":"eq","value":"software"}]}`, false},
		{"any", `{"any":[{"field":"amount","op":"lt","value":1},{"field":"category","op":"eq","value":"hardware"}]}`, true},
		{"not", `{"not":{"field":"urgent","op":"eq","value":true}}`, true},
		{"missing optional field is false", `{"field":"quantity","op":"gt","value":0}`, false},
		{"eq money against a number", `{"field":"amount","op":"eq","value":1200000}`, true},
		{"ne money", `{"field":"amount","op":"ne","value":5}`, true},
		{"eq string never equals a number", `{"field":"category","op":"ne","value":"software"}`, true},
		{"missing optional field is false under not", `{"not":{"field":"quantity","op":"gt","value":0}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c domain.Condition
			require.NoError(t, json.Unmarshal([]byte(tt.cond), &c))
			require.NoError(t, domain.ValidateCondition(c, purchaseFields))
			assert.Equal(t, tt.want, c.Evaluate(values))
		})
	}
}

func TestValidateCondition(t *testing.T) {
	tests := []struct {
		name string
		cond string
		want map[string]string
	}{
		{"unknown field", `{"field":"colour","op":"eq","value":"red"}`, map[string]string{"condition.field": "unknown_field"}},
		{"unknown op", `{"field":"amount","op":"between","value":1}`, map[string]string{"condition.op": "invalid"}},
		{"ordering op on enum", `{"field":"category","op":"gt","value":"a"}`, map[string]string{"condition.op": "type_mismatch"}},
		{"value of wrong type", `{"field":"amount","op":"gt","value":"lots"}`, map[string]string{"condition.value": "type_mismatch"}},
		{"in without a list", `{"field":"category","op":"in","value":"hardware"}`, map[string]string{"condition.value": "invalid"}},
		{"in with a bad member", `{"field":"category","op":"in","value":["hardware","food"]}`, map[string]string{"condition.value[1]": "type_mismatch"}},
		{"two forms at once", `{"all":[{"field":"amount","op":"gt","value":1}],"field":"amount"}`, map[string]string{"condition": "invalid"}},
		{"empty all", `{"all":[]}`, map[string]string{"condition.all": "invalid"}},
		{"nested path", `{"any":[{"field":"amount","op":"gt","value":1},{"not":{"field":"nope","op":"eq","value":1}}]}`, map[string]string{"condition.any[1].not.field": "unknown_field"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c domain.Condition
			require.NoError(t, json.Unmarshal([]byte(tt.cond), &c))
			assert.Equal(t, tt.want, codes(domain.ValidateCondition(c, purchaseFields)))
		})
	}
}

func TestConditionRender(t *testing.T) {
	var c domain.Condition
	require.NoError(t, json.Unmarshal([]byte(`{"all":[{"field":"amount","op":"gt","value":1000000},{"any":[{"field":"category","op":"in","value":["hardware","software"]},{"not":{"field":"urgent","op":"eq","value":true}}]}]}`), &c))
	assert.Equal(t, "Amount > $10,000.00 and (Category in hardware, software or not Urgent = true)", c.Render(purchaseFields, "USD"))
}

func TestFormatMoney(t *testing.T) {
	assert.Equal(t, "$0.05", domain.FormatMoney(5, "USD"))
	assert.Equal(t, "$1,234,567.89", domain.FormatMoney(123456789, "USD"))
	assert.Equal(t, "500.00 EUR", domain.FormatMoney(50000, "EUR"))
}

func TestValidateTemplate(t *testing.T) {
	f := newFixture()
	require.NoError(t, domain.ValidateTemplate(f.purchase(), f.dir))

	bad := f.purchase()
	bad.Currency = "usd"
	bad.Fields = append(bad.Fields, domain.FieldDecl{Name: "amount", Label: "", Type: "date"})
	bad.Stages[0].Steps[0].Approver = user(f.inactive)
	bad.Stages[1].Steps[0].Rule = domain.RuleCount
	bad.Stages[1].Steps[0].Count = 0
	bad.Stages[1].Steps[1].Name = "Finance"
	bad.Stages[1].Steps[1].Escalation = &domain.Escalation{AfterMinutes: 0, To: group(uuid.New())}
	bad.Stages[2].Name = "Manager"
	bad.Stages[2].Steps[0].Rule = domain.RuleAll
	bad.Stages[2].Condition = &domain.Condition{Field: "nope", Op: "eq", Value: 1}

	assert.Equal(t, map[string]string{
		"currency":                                    "invalid",
		"fields[5].name":                              "duplicate",
		"fields[5].label":                             "required",
		"fields[5].type":                              "invalid",
		"stages[0].steps[0].approver.id":              "not_found",
		"stages[1].steps[0].count":                    "invalid",
		"stages[1].steps[1].name":                     "duplicate",
		"stages[1].steps[1].escalation.after_minutes": "invalid",
		"stages[1].steps[1].escalation.to.id":         "not_found",
		"stages[2].name":                              "duplicate",
		"stages[2].condition.field":                   "unknown_field",
		"stages[2].steps[0].rule":                     "invalid",
	}, codes(domain.ValidateTemplate(bad, f.dir)))

	assert.Equal(t, map[string]string{"stages": "required"},
		codes(domain.ValidateTemplate(domain.TemplateDef{Currency: "USD"}, f.dir)))
}

func TestAllocateStage(t *testing.T) {
	f := newFixture()

	t.Run("excludes the requester and inactive members", func(t *testing.T) {
		stage := domain.StageDef{Steps: []domain.StepDef{{Name: "Finance", Approver: group(f.finance), Rule: domain.RuleAll}}}
		got := domain.AllocateStage(stage, f.frank, f.dir)
		assert.ElementsMatch(t, []uuid.UUID{f.fiona, f.bob}, got[0].Assignees)
		assert.Equal(t, 2, got[0].Required, "all is fixed to the eligible members at activation")
	})

	t.Run("overlap: one task, first step in stage order", func(t *testing.T) {
		stage := domain.StageDef{Steps: []domain.StepDef{
			{Name: "Managers", Approver: group(f.managers), Rule: domain.RuleAny},
			{Name: "Finance", Approver: group(f.finance), Rule: domain.RuleCount, Count: 2},
		}}
		got := domain.AllocateStage(stage, f.sarah, f.dir)
		assert.ElementsMatch(t, []uuid.UUID{f.bob, f.mia}, got[0].Assignees)
		assert.ElementsMatch(t, []uuid.UUID{f.frank, f.fiona}, got[1].Assignees, "Bob only gets the Managers task")
		assert.True(t, got[1].Reachable())
	})

	t.Run("count above eligible is unreachable", func(t *testing.T) {
		stage := domain.StageDef{Steps: []domain.StepDef{{Name: "Legal", Approver: group(f.legal), Rule: domain.RuleCount, Count: 2}}}
		assert.False(t, domain.AllocateStage(stage, f.sarah, f.dir)[0].Reachable())
	})

	t.Run("all over an empty group is unreachable", func(t *testing.T) {
		stage := domain.StageDef{Steps: []domain.StepDef{{Name: "Empty", Approver: group(f.empty), Rule: domain.RuleAll}}}
		assert.False(t, domain.AllocateStage(stage, f.sarah, f.dir)[0].Reachable())
	})
}

func TestPlanRoute(t *testing.T) {
	f := newFixture()
	def := f.purchase()

	t.Run("skips stages whose condition isn't met", func(t *testing.T) {
		plan, err := domain.PlanRoute(def, domain.Values{"amount": int64(500_000), "category": "hardware"}, f.sarah, f.dir)
		require.NoError(t, err)
		require.Len(t, plan.Stages, 3)
		assert.False(t, plan.Stages[0].Skipped)
		assert.True(t, plan.Stages[1].Skipped)
		assert.Equal(t, "condition not met: Amount > $10,000.00", plan.Stages[1].SkipReason)
		assert.True(t, plan.Stages[2].Skipped)
		assert.Equal(t, 0, plan.FirstActive())
		assert.Equal(t, -1, plan.NextActive(0))
	})

	t.Run("applies stages whose condition is met", func(t *testing.T) {
		plan, err := domain.PlanRoute(def, domain.Values{"amount": int64(1_200_000), "category": "hardware"}, f.sarah, f.dir)
		require.NoError(t, err)
		assert.False(t, plan.Stages[1].Skipped)
		assert.Equal(t, 2, plan.Stages[1].Steps[0].Required)
		assert.True(t, plan.Stages[2].Skipped)
		assert.Equal(t, 1, plan.NextActive(0))
	})

	t.Run("unroutable when the requester is the only approver", func(t *testing.T) {
		_, err := domain.PlanRoute(def, domain.Values{"amount": int64(6_000_000), "category": "hardware"}, f.leo, f.dir)
		var ue *domain.UnroutableError
		require.ErrorAs(t, err, &ue)
		assert.Equal(t, []string{"Legal", "VP"}, []string{ue.Steps[0].Step, ue.Steps[1].Step})
	})

	t.Run("all stages skipped yields no active stage", func(t *testing.T) {
		d := def
		d.Stages = []domain.StageDef{def.Stages[2]}
		plan, err := domain.PlanRoute(d, domain.Values{"amount": int64(1), "category": "hardware"}, f.sarah, f.dir)
		require.NoError(t, err)
		assert.Equal(t, -1, plan.FirstActive())
	})
}

func TestTallyOutcome(t *testing.T) {
	tests := []struct {
		name  string
		tally domain.Tally
		want  domain.StepState
	}{
		{"waiting", domain.Tally{Required: 2, Approvals: 1}, domain.StepActive},
		{"approved at quorum", domain.Tally{Required: 2, Approvals: 2}, domain.StepApproved},
		{"one rejection vetoes", domain.Tally{Required: 1, Approvals: 0, Rejections: 1}, domain.StepRejected},
		{"veto even after approvals", domain.Tally{Required: 3, Approvals: 2, Rejections: 1}, domain.StepRejected},
		{"change request ends the step", domain.Tally{Required: 2, Approvals: 1, ChangeRequests: 1}, domain.StepChangesRequested},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, tt.tally.Outcome()) })
	}
}

func TestStateTransitions(t *testing.T) {
	assert.NoError(t, domain.CanWithdraw(domain.RequestPending))
	assert.Error(t, domain.CanWithdraw(domain.RequestApproved))
	assert.NoError(t, domain.CanDecide(domain.RequestPending))
	assert.EqualError(t, domain.CanDecide(domain.RequestWithdrawn), "can't decide on a request that is withdrawn")
	assert.NoError(t, domain.CanSupersede(domain.RequestChangesRequested))
	assert.Error(t, domain.CanSupersede(domain.RequestRejected))
	assert.True(t, domain.OutcomeApprove.Valid())
	assert.False(t, domain.Outcome("maybe").Valid())
}

func TestErrorMessages(t *testing.T) {
	_, err := domain.ValidateValues(purchaseFields, map[string]any{})
	assert.EqualError(t, err, "validation failed: fields.amount: Amount is required; fields.category: Category is required")

	f := newFixture()
	_, err = domain.PlanRoute(f.purchase(), domain.Values{"amount": int64(6_000_000), "category": "hardware"}, f.leo, f.dir)
	assert.ErrorContains(t, err, "request can't be routed: Finance and Legal / Legal")
}

func TestComparisonsAcrossNumericTypes(t *testing.T) {
	cond := domain.Condition{Field: "quantity", Op: "gte", Value: 2}
	for _, v := range []any{int(2), int64(2), int32(2), float32(2), 2.0, json.Number("2")} {
		assert.True(t, cond.Evaluate(domain.Values{"quantity": v}), "%T", v)
	}
	assert.False(t, cond.Evaluate(domain.Values{"quantity": "2"}), "strings never compare as numbers")
	assert.False(t, domain.Condition{Field: "category", Op: "eq", Value: 1}.Evaluate(domain.Values{"category": "1"}))
}
