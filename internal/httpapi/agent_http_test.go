package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cn505240/ascend/internal/llm/llmtest"
	"github.com/cn505240/ascend/internal/seed"
)

func TestAgentChatAndConfirmOverHTTP(t *testing.T) {
	t.Parallel()
	script := llmtest.New(t)
	a := newAPIWithModel(t, script)
	tpl := a.templateID("time-off")

	script.Add(
		llmtest.Call("submit_request", map[string]any{"template_id": tpl, "title": "Holiday",
			"fields": map[string]any{"days": 2, "kind": "vacation", "dates": "1-2 May"}}),
		llmtest.Reply("Confirm to book 2 days off."),
	)
	var out struct {
		ConversationID string `json:"conversation_id"`
		Reply          string
		PendingAction  *struct {
			ID      string
			Tool    string
			Summary string
		} `json:"pending_action"`
		ToolCalls []struct{ Name, Status string } `json:"tool_calls"`
	}
	a.as(seed.Sarah, http.MethodPost, "/agent/chat", map[string]any{"message": "Book 1-2 May off"}, http.StatusOK, &out)
	require.NotNil(t, out.PendingAction)
	assert.Equal(t, "submit_request", out.PendingAction.Tool)

	var conv struct {
		Messages      []struct{ Role, Text string }
		PendingAction *struct{ ID string } `json:"pending_action"`
	}
	a.as(seed.Sarah, http.MethodGet, "/agent/conversations/"+out.ConversationID, nil, http.StatusOK, &conv)
	require.NotNil(t, conv.PendingAction)
	assert.Equal(t, out.PendingAction.ID, conv.PendingAction.ID)

	var p problem
	a.as(seed.Bob, http.MethodGet, "/agent/conversations/"+out.ConversationID, nil, http.StatusNotFound, &p)

	a.as(seed.Sarah, http.MethodPost, "/agent/chat", map[string]any{"conversation_id": out.ConversationID,
		"confirm_action_id": out.PendingAction.ID}, http.StatusOK, &out)
	assert.Contains(t, out.Reply, `Submitted "Holiday"`)
	assert.Nil(t, out.PendingAction)

	var trace struct {
		Turns []struct {
			UserMessage string `json:"user_message"`
			ToolCalls   int    `json:"tool_calls"`
		}
	}
	a.as(seed.Sarah, http.MethodGet, "/agent/conversations/"+out.ConversationID+"/trace", nil, http.StatusOK, &trace)
	require.Len(t, trace.Turns, 1)
	assert.Equal(t, "Book 1-2 May off", trace.Turns[0].UserMessage)
	assert.Equal(t, 1, trace.Turns[0].ToolCalls)
}

func TestAgentDisabledWithoutModel(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	var p problem
	a.as(seed.Sarah, http.MethodPost, "/agent/chat", map[string]any{"message": "hi"}, http.StatusServiceUnavailable, &p)
	assert.Equal(t, "upstream_unavailable", p.Type)
}
