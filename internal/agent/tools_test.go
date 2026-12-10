package agent_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cn505240/ascend/internal/agent"
	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/llm"
	"github.com/cn505240/ascend/internal/llm/llmtest"
	"github.com/cn505240/ascend/internal/seed"
)

// submitAsSarah creates a $5,000 laptop request directly through the service.
func (e *env) submitAsSarah(t *testing.T, title string) app.RequestView {
	t.Helper()
	req, err := e.svc.SubmitRequest(t.Context(), e.as(seed.Sarah), app.SubmitInput{
		TemplateID: e.templates["purchase-request"], Title: title, Fields: laptopFields(500000)})
	require.NoError(t, err)
	return req
}

func bobsTask(req app.RequestView) uuid.UUID {
	for _, task := range req.Stages[0].Steps[0].Tasks {
		if task.Assignee.ID == seed.Bob {
			return task.ID
		}
	}
	return uuid.Nil
}

// call runs one tool through a scripted turn and returns what the agent sent back to the model.
func (e *env) call(t *testing.T, who uuid.UUID, tool string, input any) (agent.ChatOutput, llmtest.ToolResult) {
	t.Helper()
	var got llmtest.ToolResult
	e.script.Add(llmtest.Call(tool, input), llmtest.Reply("ok").Then(func(t testing.TB, req llm.Request) {
		got = result(t, req)
	}))
	return e.say(who, nil, "use "+tool), got
}

func TestRejectAndRequestChangesTools(t *testing.T) {
	t.Parallel()
	e := newEnv(t, agent.Config{})

	t.Run("reject needs a comment, then rejects the request on confirmation", func(t *testing.T) {
		req := e.submitAsSarah(t, "Reject me")
		_, res := e.call(t, seed.Bob, "reject_request", map[string]any{"task_id": bobsTask(req)})
		assert.True(t, res.IsError)
		assert.Contains(t, res.Text, `"path":"comment"`)

		out, res := e.call(t, seed.Bob, "reject_request", map[string]any{"task_id": bobsTask(req), "comment": "Over budget"})
		assert.Contains(t, res.Text, "This rejects the whole request")
		done := e.confirm(seed.Bob, out)
		assert.Equal(t, `Rejected "Reject me". It is now rejected.`, done.Reply)
	})

	t.Run("request changes sends it back", func(t *testing.T) {
		req := e.submitAsSarah(t, "Change me")
		out, res := e.call(t, seed.Bob, "request_changes", map[string]any{"task_id": bobsTask(req), "comment": "Attach a quote"})
		assert.Contains(t, res.Text, "sends it back to the requester")
		done := e.confirm(seed.Bob, out)
		assert.Equal(t, `Requested changes to "Change me". It is now changes requested.`, done.Reply)
	})
}

func TestWithdrawTool(t *testing.T) {
	t.Parallel()
	e := newEnv(t, agent.Config{})
	req := e.submitAsSarah(t, "Withdraw me")

	_, res := e.call(t, seed.Bob, "withdraw_request", map[string]any{"request_id": req.ID})
	assert.True(t, res.IsError, "only the requester can withdraw")
	assert.Contains(t, res.Text, `"error":"forbidden"`)

	out, res := e.call(t, seed.Sarah, "withdraw_request", map[string]any{"request_id": req.ID})
	assert.Contains(t, res.Text, "open approval tasks will be cancelled")
	done := e.confirm(seed.Sarah, out)
	assert.Equal(t, `Withdrew "Withdraw me".`, done.Reply)
}

func TestCreateDelegationTool(t *testing.T) {
	t.Parallel()
	e := newEnv(t, agent.Config{})
	ends := e.clock.now().Add(48 * time.Hour).Format(time.RFC3339)

	_, res := e.call(t, seed.Bob, "create_delegation", map[string]any{"delegate_id": seed.Bob, "ends_at": ends})
	assert.True(t, res.IsError, "can't delegate to yourself")

	out, res := e.call(t, seed.Bob, "create_delegation", map[string]any{"delegate_id": seed.Vera, "ends_at": ends})
	assert.Contains(t, res.Text, "Let Vera Ivanova act on your approval tasks")
	done := e.confirm(seed.Bob, out)
	assert.Contains(t, done.Reply, "Done: Vera Ivanova can act on your approval tasks until")

	list, _, err := e.svc.ListDelegations(t.Context(), e.as(seed.Bob), "", app.Page{})
	require.NoError(t, err)
	assert.Len(t, list, 1)
}

func TestReadTools(t *testing.T) {
	t.Parallel()
	e := newEnv(t, agent.Config{})
	req := e.submitAsSarah(t, "Read me")

	t.Run("preview_request_route", func(t *testing.T) {
		_, res := e.call(t, seed.Sarah, "preview_request_route", map[string]any{
			"template_id": e.templates["purchase-request"], "title": "Big", "fields": laptopFields(1200000)})
		var pv app.RoutePreview
		require.NoError(t, json.Unmarshal([]byte(res.Text), &pv))
		assert.False(t, pv.Stages[1].Skipped, "Finance and Legal apply over $10,000")
		assert.Len(t, e.myRequests(seed.Sarah), 1, "a preview submits nothing")
	})

	t.Run("get_request", func(t *testing.T) {
		_, res := e.call(t, seed.Sarah, "get_request", map[string]any{"request_id": req.ID})
		assert.Contains(t, res.Text, `"title":"Read me"`)
		_, res = e.call(t, seed.Frank, "get_request", map[string]any{"request_id": req.ID})
		assert.True(t, res.IsError)
		assert.Contains(t, res.Text, `"error":"not_found"`)
	})

	t.Run("get_audit_history", func(t *testing.T) {
		_, res := e.call(t, seed.Sarah, "get_audit_history", map[string]any{"request_id": req.ID})
		assert.Contains(t, res.Text, `"action":"request.submitted"`)
	})

	t.Run("find_users", func(t *testing.T) {
		_, res := e.call(t, seed.Sarah, "find_users", map[string]any{"query": "vera"})
		assert.Contains(t, res.Text, "Vera Ivanova")
	})

	t.Run("search_requests in my own requests", func(t *testing.T) {
		_, res := e.call(t, seed.Sarah, "search_requests", map[string]any{"query": "read", "scope": "mine"})
		var hits []struct {
			Title string
			State string
		}
		require.NoError(t, json.Unmarshal([]byte(res.Text), &hits))
		require.Len(t, hits, 1)
		assert.Equal(t, "pending", hits[0].State)
	})

	t.Run("malformed input and unknown tools", func(t *testing.T) {
		_, res := e.call(t, seed.Sarah, "get_request", map[string]any{"request_id": "not-a-uuid"})
		assert.True(t, res.IsError)
		assert.Contains(t, res.Text, "invalid tool input")
		_, res = e.call(t, seed.Sarah, "drop_tables", map[string]any{})
		assert.True(t, res.IsError)
		assert.Contains(t, res.Text, "unknown_tool")
	})
}
