package seed

import (
	"context"

	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/domain"
)

func group(id [16]byte) domain.Approver { return domain.Approver{Type: domain.ApproverGroup, ID: id} }

func over(minor int64) *domain.Condition {
	return &domain.Condition{Field: "amount", Op: "gt", Value: float64(minor)}
}

// PurchaseRequest is the demo's main workflow: a manager, then Finance (two of them) and Legal in
// parallel over $10,000, then the VP over $50,000.
func PurchaseRequest() app.TemplateInput {
	return app.TemplateInput{
		Key:         "purchase-request",
		Name:        "Purchase Request",
		Description: "Buying equipment, software or services for the business, e.g. laptops, licences, contractors.",
		Definition: domain.TemplateDef{
			Currency: "USD",
			Fields: []domain.FieldDecl{
				{Name: "amount", Label: "Amount", Type: domain.FieldMoney, Required: true, Description: "Total cost in cents"},
				{Name: "category", Label: "Category", Type: domain.FieldEnum, Required: true, Options: []string{"hardware", "software", "services"}},
				{Name: "vendor", Label: "Vendor", Type: domain.FieldString, Required: true},
				{Name: "justification", Label: "Justification", Type: domain.FieldString, Required: true, Description: "Why the business needs it"},
			},
			Stages: []domain.StageDef{
				{Name: "Manager approval", Steps: []domain.StepDef{
					{Name: "Manager", Approver: group(Managers), Rule: domain.RuleAny},
				}},
				{Name: "Finance and Legal review", Condition: over(1_000_000), Steps: []domain.StepDef{
					{Name: "Finance", Approver: group(Finance), Rule: domain.RuleCount, Count: 2,
						Escalation: &domain.Escalation{AfterMinutes: 48 * 60, To: group(VP)}},
					{Name: "Legal", Approver: group(Legal), Rule: domain.RuleAny},
				}},
				{Name: "VP approval", Condition: over(5_000_000), Steps: []domain.StepDef{
					{Name: "VP", Approver: group(VP), Rule: domain.RuleAny},
				}},
			},
		},
	}
}

// ExpenseReport reimburses spending; Finance only looks at larger claims.
func ExpenseReport() app.TemplateInput {
	return app.TemplateInput{
		Key:         "expense-report",
		Name:        "Expense Report",
		Description: "Reimbursement for money already spent on business costs, e.g. travel, meals, conferences.",
		Definition: domain.TemplateDef{
			Currency: "USD",
			Fields: []domain.FieldDecl{
				{Name: "amount", Label: "Amount", Type: domain.FieldMoney, Required: true, Description: "Total to reimburse in cents"},
				{Name: "category", Label: "Category", Type: domain.FieldEnum, Required: true, Options: []string{"travel", "meals", "conference", "other"}},
				{Name: "description", Label: "Description", Type: domain.FieldString, Required: true},
			},
			Stages: []domain.StageDef{
				{Name: "Manager approval", Steps: []domain.StepDef{{Name: "Manager", Approver: group(Managers), Rule: domain.RuleAny}}},
				{Name: "Finance review", Condition: over(100_000), Steps: []domain.StepDef{{Name: "Finance", Approver: group(Finance), Rule: domain.RuleAny}}},
			},
		},
	}
}

// TimeOff needs a manager only.
func TimeOff() app.TemplateInput {
	return app.TemplateInput{
		Key:         "time-off",
		Name:        "Time Off",
		Description: "Vacation, personal or other leave from work.",
		Definition: domain.TemplateDef{
			Currency: "USD",
			Fields: []domain.FieldDecl{
				{Name: "days", Label: "Working days", Type: domain.FieldNumber, Required: true},
				{Name: "kind", Label: "Kind of leave", Type: domain.FieldEnum, Required: true, Options: []string{"vacation", "personal", "other"}},
				{Name: "dates", Label: "Dates", Type: domain.FieldString, Required: true, Description: "e.g. 3-7 March"},
			},
			Stages: []domain.StageDef{
				{Name: "Manager approval", Steps: []domain.StepDef{{Name: "Manager", Approver: group(Managers), Rule: domain.RuleAny}}},
			},
		},
	}
}

// Templates creates the demo templates as Ada, the admin.
func Templates(ctx context.Context, svc *app.Service) error {
	ada, err := svc.Authenticate(ctx, Ada)
	if err != nil {
		return err
	}
	for _, in := range []app.TemplateInput{PurchaseRequest(), ExpenseReport(), TimeOff()} {
		if _, err := svc.CreateTemplate(ctx, ada, in); err != nil {
			return err
		}
	}
	return nil
}
