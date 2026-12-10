package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A local stand-in for the Messages API, so the adapter's request and response handling is
// tested against the real SDK without network access or a key.
func TestClaudeSendAgainstMockAPI(t *testing.T) {
	var got map[string]any
	var gotBeta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(body, &got))
		gotBeta = r.Header.Get("anthropic-beta")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
		  "stop_reason": "tool_use", "stop_sequence": null,
		  "content": [
		    {"type": "thinking", "thinking": "User wants approvals.", "signature": "sig"},
		    {"type": "text", "text": "Let me check."},
		    {"type": "tool_use", "id": "toolu_1", "name": "get_pending_approvals", "input": {"limit": 5}}
		  ],
		  "usage": {"input_tokens": 100, "output_tokens": 20, "cache_read_input_tokens": 80, "cache_creation_input_tokens": 0}
		}`))
	}))
	defer srv.Close()

	c := NewClaude(ClaudeConfig{APIKey: "test", Model: "claude-opus-5-5", Effort: "low", RefusalFallback: true,
		Options: []option.RequestOption{option.WithBaseURL(srv.URL)}})
	history := []Message{
		UserText("hi"),
		json.RawMessage(`{"role":"assistant","content":[{"type":"thinking","thinking":"t","signature":"s1"},{"type":"text","text":"Hello"}]}`),
		UserText("What's waiting for me?"),
	}
	resp, err := c.Send(t.Context(), Request{
		System: "static", Context: "You are talking to Bob.",
		Tools:    []Tool{{Name: "get_pending_approvals", Description: "inbox", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"limit": map[string]any{"type": "integer"}}, "required": []string{}}}},
		Messages: history,
	})
	require.NoError(t, err)

	// Request: cached system prompt, per-user context after it, adaptive summarised thinking,
	// explicit effort, the server-side fallback opt-in, and history replayed verbatim.
	system := got["system"].([]any)
	assert.Equal(t, "static", system[0].(map[string]any)["text"])
	assert.NotNil(t, system[0].(map[string]any)["cache_control"])
	assert.Equal(t, "You are talking to Bob.", system[1].(map[string]any)["text"])
	assert.Equal(t, map[string]any{"type": "adaptive", "display": "summarized"}, got["thinking"])
	assert.Equal(t, map[string]any{"effort": "low"}, got["output_config"])
	assert.Equal(t, "default", got["fallbacks"])
	assert.Contains(t, gotBeta, "server-side-fallback-2026-07-01")
	replayed, _ := json.Marshal(got["messages"].([]any)[1])
	assert.JSONEq(t, string(history[1]), string(replayed))

	// Response.
	assert.Equal(t, StopToolUse, resp.StopReason)
	assert.Equal(t, "Let me check.", resp.Text)
	assert.Equal(t, "User wants approvals.", resp.Thinking)
	require.Len(t, resp.ToolUses, 1)
	assert.Equal(t, "get_pending_approvals", resp.ToolUses[0].Name)
	assert.JSONEq(t, `{"limit":5}`, string(resp.ToolUses[0].Input))
	assert.Equal(t, int64(80), resp.Usage.CacheReadTokens)
	var msg struct {
		Role    string            `json:"role"`
		Content []json.RawMessage `json:"content"`
	}
	require.NoError(t, json.Unmarshal(resp.Message, &msg))
	assert.Equal(t, "assistant", msg.Role)
	assert.Len(t, msg.Content, 3, "the assistant message keeps every block, thinking included")
}

func TestClaudeClassifiesErrors(t *testing.T) {
	for _, tc := range []struct {
		status    int
		retryable bool
	}{{429, true}, {529, true}, {500, true}, {400, false}, {401, false}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"x","message":"nope"}}`))
		}))
		c := NewClaude(ClaudeConfig{APIKey: "k", Model: "m", Effort: "low", Options: []option.RequestOption{option.WithBaseURL(srv.URL)}})
		_, err := c.Send(t.Context(), Request{System: "s", Messages: []Message{UserText("hi")}})
		srv.Close()
		var ae *APIError
		require.ErrorAs(t, err, &ae)
		assert.Equal(t, tc.status, ae.Status)
		assert.Equal(t, tc.retryable, IsRetryable(err), "status %d", tc.status)
	}
}

func TestClaudeConnectionErrorsAreRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close() // nothing is listening any more
	c := NewClaude(ClaudeConfig{APIKey: "k", Model: "m", Effort: "low", Options: []option.RequestOption{option.WithBaseURL(url)}})
	_, err := c.Send(t.Context(), Request{System: "s", Messages: []Message{UserText("hi")}})
	require.Error(t, err)
	assert.True(t, IsRetryable(err))
	assert.Contains(t, err.Error(), "model call failed")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = c.Send(ctx, Request{System: "s", Messages: []Message{UserText("hi")}})
	assert.False(t, IsRetryable(err), "a cancelled call is not retried")
	assert.ErrorIs(t, err, context.Canceled)
}
