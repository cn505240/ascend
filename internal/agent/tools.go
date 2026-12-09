package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/domain"
)

// tool is one capability offered to the model. Read tools run immediately. Write tools never
// run when the model calls them: prepare validates and previews, and execute runs only after
// the user confirms through the API.
type tool struct {
	name        string
	description string
	schema      map[string]any
	// perm, if set, hides the tool from callers whose role lacks it.
	perm app.Permission

	read    func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (any, error)
	prepare func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (summary string, preview any, err error)
	execute func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (reply string, result any, err error)
}

func (t tool) isWrite() bool { return t.prepare != nil }

func obj(required []string, props map[string]any) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required}
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func id(desc string) map[string]any {
	return map[string]any{"type": "string", "format": "uuid", "description": desc}
}

func decode[T any](in json.RawMessage) (T, error) {
	var v T
	if err := json.Unmarshal(in, &v); err != nil {
		return v, &app.Error{Code: app.CodeValidation, Status: 422, Detail: "invalid tool input: " + err.Error()}
	}
	return v, nil
}

func waiting(r app.RequestView) string {
	if r.State != "pending" {
		return fmt.Sprintf("It is now %s.", strings.ReplaceAll(r.State, "_", " "))
	}
	names := make([]string, len(r.WaitingOn))
	for i, w := range r.WaitingOn {
		names[i] = w.Name
	}
	return fmt.Sprintf("It's at the %q stage, waiting on %s.", *r.CurrentStage, strings.Join(names, ", "))
}

var allTools = []tool{
	{
		name:        "list_workflows",
		description: "List the active approval workflows with their descriptions. Use it to choose the workflow that fits what the user wants approved.",
		schema:      obj(nil, map[string]any{}),
		read: func(ctx context.Context, svc *app.Service, p app.Principal, _ json.RawMessage) (any, error) {
			items, _, err := svc.ListTemplates(ctx, p, false, app.Page{Limit: 100})
			return items, err
		},
	},
	{
		name:        "get_workflow",
		description: "Get a workflow's declared request fields (with types and which are required) and its approval route. Read this before submitting so you know what to ask the user for.",
		schema:      obj([]string{"workflow_id"}, map[string]any{"workflow_id": id("The workflow template id")}),
		read: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (any, error) {
			args, err := decode[struct {
				WorkflowID uuid.UUID `json:"workflow_id"`
			}](in)
			if err != nil {
				return nil, err
			}
			v, err := svc.GetTemplate(ctx, p, args.WorkflowID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"id": v.ID, "name": v.Name, "description": v.Description, "version": v.CurrentVersion,
				"currency": v.CurrentVersionDetail.Definition.Currency, "fields": v.CurrentVersionDetail.Definition.Fields,
				"route": v.CurrentVersionDetail.Route}, nil
		},
	},
	{
		name:        "find_users",
		description: "Find people by name or email, e.g. to resolve 'Sarah' or a delegate.",
		schema:      obj([]string{"query"}, map[string]any{"query": str("Part of a name or email")}),
		read: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (any, error) {
			args, err := decode[struct{ Query string }](in)
			if err != nil {
				return nil, err
			}
			return svc.FindUsers(ctx, p, args.Query)
		},
	},
	{
		name:        "find_groups",
		description: "Find approver groups by name (e.g. 'Finance', 'VP'), with their members.",
		schema:      obj(nil, map[string]any{"query": str("Part of a group name; empty lists all groups")}),
		read: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (any, error) {
			args, err := decode[struct{ Query string }](in)
			if err != nil {
				return nil, err
			}
			return svc.FindGroups(ctx, p, args.Query)
		},
	},
	{
		name: "search_requests",
		description: "Search requests by words in the title, the requester's name or the workflow name. " +
			"scope 'awaiting_me' searches requests with a task the user can act on now (including as a delegate) and returns the task_id to decide on; " +
			"'mine' searches the user's own requests. Use it to resolve references like \"Sarah's laptop request\".",
		schema: obj([]string{"scope"}, map[string]any{
			"query": str("Words to match; empty matches everything in scope"),
			"scope": map[string]any{"type": "string", "enum": []string{"awaiting_me", "mine"}},
		}),
		read: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (any, error) {
			args, err := decode[struct{ Query, Scope string }](in)
			if err != nil {
				return nil, err
			}
			words := strings.Fields(strings.ToLower(args.Query))
			matches := func(fields ...string) bool {
				hay := strings.ToLower(strings.Join(fields, " "))
				for _, w := range words {
					// "sarah's" matches Sarah: drop a possessive, not arbitrary s and ' characters.
					w = strings.TrimSuffix(strings.TrimSuffix(w, "'s"), "’s")
					if !strings.Contains(hay, w) {
						return false
					}
				}
				return true
			}
			type hit struct {
				RequestID uuid.UUID  `json:"request_id"`
				TaskID    *uuid.UUID `json:"task_id,omitempty"`
				Title     string     `json:"title"`
				Workflow  string     `json:"workflow"`
				Requester string     `json:"requester"`
				State     string     `json:"state,omitempty"`
				Fields    []string   `json:"fields,omitempty"`
				ActingAs  string     `json:"acting_as,omitempty"`
				Since     time.Time  `json:"since"`
			}
			hits := []hit{}
			if args.Scope == "mine" {
				items, _, err := svc.ListRequests(ctx, p, app.ScopeMine, "", app.Page{Limit: 100})
				if err != nil {
					return nil, err
				}
				for _, r := range items {
					if matches(r.Title, r.Template.Name, r.Requester.Name) {
						hits = append(hits, hit{RequestID: r.ID, Title: r.Title, Workflow: r.Template.Name,
							Requester: r.Requester.Name, State: r.State, Since: r.CreatedAt})
					}
				}
				return hits, nil
			}
			tasks, _, err := svc.Inbox(ctx, p, app.Page{Limit: 100})
			if err != nil {
				return nil, err
			}
			for _, t := range tasks {
				if matches(t.Request.Title, t.Request.Workflow, t.Request.Requester.Name) {
					id := t.ID
					hits = append(hits, hit{RequestID: t.Request.ID, TaskID: &id, Title: t.Request.Title, Workflow: t.Request.Workflow,
						Requester: t.Request.Requester.Name, Fields: t.Request.FieldsText, ActingAs: t.ActingAs, Since: t.CreatedAt})
				}
			}
			return hits, nil
		},
	},
	{
		name:        "get_request",
		description: "Get a request's full detail: fields, route, current stage, who it's waiting on, decisions.",
		schema:      obj([]string{"request_id"}, map[string]any{"request_id": id("The request id")}),
		read: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (any, error) {
			args, err := decode[struct {
				RequestID uuid.UUID `json:"request_id"`
			}](in)
			if err != nil {
				return nil, err
			}
			return svc.GetRequest(ctx, p, args.RequestID)
		},
	},
	{
		name:        "get_pending_approvals",
		description: "List the tasks waiting for the user's decision, including tasks they hold as someone's delegate (acting_as 'delegate').",
		schema:      obj(nil, map[string]any{}),
		read: func(ctx context.Context, svc *app.Service, p app.Principal, _ json.RawMessage) (any, error) {
			items, _, err := svc.Inbox(ctx, p, app.Page{Limit: 100})
			return items, err
		},
	},
	{
		name:        "get_audit_history",
		description: "Get the audit trail of a request: every action, who took it, when, and whether via the API or the assistant.",
		schema:      obj([]string{"request_id"}, map[string]any{"request_id": id("The request id")}),
		read: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (any, error) {
			args, err := decode[struct {
				RequestID uuid.UUID `json:"request_id"`
			}](in)
			if err != nil {
				return nil, err
			}
			items, _, err := svc.RequestAudit(ctx, p, args.RequestID, app.Page{Limit: 100})
			return items, err
		},
	},
	{
		name:        "preview_request_route",
		description: "Dry-run a submission: validates the fields and shows which stages apply and who would approve, without submitting anything.",
		schema:      submitSchema,
		read: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (any, error) {
			args, err := decode[app.SubmitInput](in)
			if err != nil {
				return nil, err
			}
			return svc.PreviewRequest(ctx, p, args)
		},
	},
	{
		name: "submit_request",
		description: "Submit a request for approval. This does NOT submit immediately: it validates and returns a preview, " +
			"and the user must confirm it with the confirm control. Money fields are integer cents (e.g. $5,000 is 500000).",
		schema: submitSchema,
		perm:   app.PermRequestsSubmit,
		prepare: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (string, any, error) {
			args, err := decode[app.SubmitInput](in)
			if err != nil {
				return "", nil, err
			}
			pv, err := svc.PreviewRequest(ctx, p, args)
			if err != nil {
				return "", nil, err
			}
			summary := fmt.Sprintf("Submit %q to the %s workflow (%s)", pv.Title, pv.Template.Name, strings.Join(pv.Fields, "; "))
			return summary, pv, nil
		},
		execute: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (string, any, error) {
			args, err := decode[app.SubmitInput](in)
			if err != nil {
				return "", nil, err
			}
			r, err := svc.SubmitRequest(ctx, p, args)
			if err != nil {
				return "", nil, err
			}
			return fmt.Sprintf("Submitted %q. %s", r.Title, waiting(r)), r, nil
		},
	},
	decisionTool("approve_request", domain.OutcomeApprove,
		"Approve a task (by task_id from get_pending_approvals or search_requests). Returns a preview; the user must confirm it with the confirm control."),
	decisionTool("reject_request", domain.OutcomeReject,
		"Reject a task; this rejects the whole request. A comment explaining why is required. Returns a preview; the user must confirm it."),
	decisionTool("request_changes", domain.OutcomeRequestChanges,
		"Send a request back to the requester for changes; this closes it. A comment saying what to change is required. Returns a preview; the user must confirm it."),
	{
		name:        "withdraw_request",
		description: "Withdraw one of the user's own pending requests. Returns a preview; the user must confirm it.",
		schema:      obj([]string{"request_id"}, map[string]any{"request_id": id("The request id")}),
		prepare: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (string, any, error) {
			args, err := decode[struct {
				RequestID uuid.UUID `json:"request_id"`
			}](in)
			if err != nil {
				return "", nil, err
			}
			r, err := svc.PrepareWithdraw(ctx, p, args.RequestID)
			if err != nil {
				return "", nil, err
			}
			return fmt.Sprintf("Withdraw %q; its open approval tasks will be cancelled", r.Title), map[string]any{"request": r.ID, "title": r.Title, "state": r.State}, nil
		},
		execute: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (string, any, error) {
			args, err := decode[struct {
				RequestID uuid.UUID `json:"request_id"`
			}](in)
			if err != nil {
				return "", nil, err
			}
			r, err := svc.WithdrawRequest(ctx, p, args.RequestID)
			if err != nil {
				return "", nil, err
			}
			return fmt.Sprintf("Withdrew %q.", r.Title), r, nil
		},
	},
	{
		name:        "create_delegation",
		description: "Temporarily let someone else act on the user's approval tasks (e.g. while on holiday). Times are RFC 3339. Returns a preview; the user must confirm it.",
		schema: obj([]string{"delegate_id", "ends_at"}, map[string]any{
			"delegate_id": id("Who receives the authority (from find_users)"),
			"starts_at":   str("When it starts, RFC 3339; omit for now"),
			"ends_at":     str("When it ends, RFC 3339"),
		}),
		perm: app.PermDelegationsManageOwn,
		prepare: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (string, any, error) {
			args, err := decode[app.DelegationInput](in)
			if err != nil {
				return "", nil, err
			}
			d, err := svc.PrepareDelegation(ctx, p, args)
			if err != nil {
				return "", nil, err
			}
			return fmt.Sprintf("Let %s act on your approval tasks from %s until %s", d.Delegate.Name,
				d.StartsAt.Format(time.RFC1123), d.EndsAt.Format(time.RFC1123)), d, nil
		},
		execute: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (string, any, error) {
			args, err := decode[app.DelegationInput](in)
			if err != nil {
				return "", nil, err
			}
			d, err := svc.CreateDelegation(ctx, p, args)
			if err != nil {
				return "", nil, err
			}
			return fmt.Sprintf("Done: %s can act on your approval tasks until %s.", d.Delegate.Name, d.EndsAt.Format(time.RFC1123)), d, nil
		},
	},
	{
		name: "create_workflow_template",
		description: "Create a new approval workflow (admin only). Stages run in order; a stage's optional condition skips it when false; steps in a stage run in parallel. " +
			"Approvers are a user or group id (from find_users/find_groups); rule is 'any', 'count' (with count N) or 'all'; user approvers use 'any'. " +
			"Conditions are JSON trees: {\"all\":[...]}, {\"any\":[...]}, {\"not\":{...}} or {\"field\",\"op\",\"value\"} with ops eq, ne, gt, gte, lt, lte, in. " +
			"Money is integer cents. Returns a validated preview; the user must confirm it.",
		schema: obj([]string{"key", "name", "description", "definition"}, map[string]any{
			"key":         str("Unique slug, lowercase letters, digits and hyphens, e.g. 'large-purchase'"),
			"name":        str("Display name"),
			"description": str("What the workflow is for; used to match future requests to it"),
			"definition": obj([]string{"currency", "fields", "stages"}, map[string]any{
				"currency": str("ISO currency code, e.g. USD"),
				"fields": map[string]any{"type": "array", "items": obj([]string{"name", "label", "type", "required"}, map[string]any{
					"name":     str("snake_case field name"),
					"label":    str("Human label"),
					"type":     map[string]any{"type": "string", "enum": []string{"string", "number", "money", "enum", "boolean"}},
					"required": map[string]any{"type": "boolean"},
					"options":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				})},
				"stages": map[string]any{"type": "array", "items": obj([]string{"name", "steps"}, map[string]any{
					"name":      str("Stage name"),
					"condition": map[string]any{"type": "object", "description": "Optional condition tree"},
					"steps": map[string]any{"type": "array", "items": obj([]string{"name", "approver", "rule"}, map[string]any{
						"name":     str("Step name"),
						"approver": obj([]string{"type", "id"}, map[string]any{"type": map[string]any{"type": "string", "enum": []string{"user", "group"}}, "id": id("User or group id")}),
						"rule":     map[string]any{"type": "string", "enum": []string{"any", "count", "all"}},
						"count":    map[string]any{"type": "integer", "minimum": 1},
					})},
				})},
			}),
		}),
		perm: app.PermTemplatesWrite,
		prepare: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (string, any, error) {
			args, err := decode[app.TemplateInput](in)
			if err != nil {
				return "", nil, err
			}
			pv, err := svc.PreviewTemplate(ctx, p, args)
			if err != nil {
				return "", nil, err
			}
			return fmt.Sprintf("Create the %q workflow: %s", pv.Name, strings.Join(pv.Route, " → ")), pv, nil
		},
		execute: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (string, any, error) {
			args, err := decode[app.TemplateInput](in)
			if err != nil {
				return "", nil, err
			}
			v, err := svc.CreateTemplate(ctx, p, args)
			if err != nil {
				return "", nil, err
			}
			return fmt.Sprintf("Created the %q workflow (version %d). New requests can use it now.", v.Name, v.CurrentVersion), v, nil
		},
	},
}

var submitSchema = obj([]string{"template_id", "title", "fields"}, map[string]any{
	"template_id":           id("The workflow template id (from list_workflows)"),
	"title":                 str("Short title, e.g. 'MacBook Pro for new hire'"),
	"fields":                map[string]any{"type": "object", "description": "Values for the workflow's declared fields. Money is integer cents."},
	"supersedes_request_id": id("When resubmitting after changes were requested: the earlier request's id"),
})

func decisionTool(name string, outcome domain.Outcome, description string) tool {
	required := []string{"task_id"}
	if outcome != domain.OutcomeApprove {
		required = append(required, "comment")
	}
	type input struct {
		TaskID  uuid.UUID `json:"task_id"`
		Comment string    `json:"comment"`
	}
	return tool{
		name:        name,
		description: description,
		schema:      obj(required, map[string]any{"task_id": id("The task id"), "comment": str("Comment recorded with the decision")}),
		prepare: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (string, any, error) {
			args, err := decode[input](in)
			if err != nil {
				return "", nil, err
			}
			pv, err := svc.PrepareDecision(ctx, p, args.TaskID, app.DecideInput{Outcome: outcome, Comment: args.Comment})
			if err != nil {
				return "", nil, err
			}
			return pv.Summary, pv, nil
		},
		execute: func(ctx context.Context, svc *app.Service, p app.Principal, in json.RawMessage) (string, any, error) {
			args, err := decode[input](in)
			if err != nil {
				return "", nil, err
			}
			r, err := svc.Decide(ctx, p, args.TaskID, app.DecideInput{Outcome: outcome, Comment: args.Comment})
			if err != nil {
				return "", nil, err
			}
			verb := map[domain.Outcome]string{domain.OutcomeApprove: "Approved", domain.OutcomeReject: "Rejected",
				domain.OutcomeRequestChanges: "Requested changes to"}[outcome]
			return fmt.Sprintf("%s %q. %s", verb, r.Title, waiting(r)), r, nil
		},
	}
}

func toolsFor(p app.Principal) []tool {
	out := make([]tool, 0, len(allTools))
	for _, t := range allTools {
		if t.perm == "" || p.Can(t.perm) {
			out = append(out, t)
		}
	}
	return out
}
