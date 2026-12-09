// Package llm is the agent's view of a language model: one request/response call with tools.
// Messages are kept as raw API JSON so history replays verbatim (thinking blocks included),
// which the model's preserved-thinking checks require.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// Message is one conversation message in Messages API JSON: {"role": ..., "content": [...]}.
type Message = json.RawMessage

// UserText builds a user message with one text block.
func UserText(text string) Message {
	b, _ := json.Marshal(map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}})
	return b
}

// AssistantText builds an assistant message with one text block.
func AssistantText(text string) Message {
	b, _ := json.Marshal(map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": text}}})
	return b
}

// ToolResult is the outcome of one tool call.
type ToolResult struct {
	ToolUseID string
	Content   string
	IsError   bool
}

// ToolResults builds the user message that answers every tool call of the previous turn.
func ToolResults(results []ToolResult) Message {
	blocks := make([]any, len(results))
	for i, r := range results {
		blocks[i] = map[string]any{"type": "tool_result", "tool_use_id": r.ToolUseID,
			"content": []any{map[string]any{"type": "text", "text": r.Content}}, "is_error": r.IsError}
	}
	b, _ := json.Marshal(map[string]any{"role": "user", "content": blocks})
	return b
}

// Tool is a tool the model may call.
type Tool struct {
	Name        string
	Description string
	InputSchema map[string]any
}

// Request is one model call.
type Request struct {
	// System is the stable system prompt; it is cached together with the tools.
	System string
	// Context is per-user context placed after the cache breakpoint.
	Context  string
	Tools    []Tool
	Messages []Message
}

// ToolUse is a tool call the model made.
type ToolUse struct {
	ID    string
	Name  string
	Input json.RawMessage
}

// Usage is token accounting for one call.
type Usage struct {
	InputTokens     int64
	OutputTokens    int64
	CacheReadTokens int64
}

// Response is the model's reply.
type Response struct {
	// Message is the assistant message to append to history, verbatim.
	Message    Message
	StopReason string
	Text       string
	ToolUses   []ToolUse
	Thinking   string
	Model      string
	Usage      Usage
}

// Stop reasons the agent handles.
const (
	StopEndTurn   = "end_turn"
	StopToolUse   = "tool_use"
	StopMaxTokens = "max_tokens"
	StopRefusal   = "refusal"
	StopPauseTurn = "pause_turn"
)

// Model sends one request.
type Model interface {
	Send(ctx context.Context, req Request) (Response, error)
}

// APIError is a failed call. Retryable errors (rate limits, overload, server and connection
// errors) are worth trying again; others aren't.
type APIError struct {
	Status    int
	Retryable bool
	Err       error
}

func (e *APIError) Error() string {
	if e.Status == 0 {
		return fmt.Sprintf("model call failed: %v", e.Err)
	}
	return fmt.Sprintf("model call failed with status %d: %v", e.Status, e.Err)
}

func (e *APIError) Unwrap() error { return e.Err }

// IsRetryable reports whether err is worth retrying.
func IsRetryable(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Retryable
}

// Role returns a message's role.
func Role(m Message) string {
	var v struct {
		Role string `json:"role"`
	}
	_ = json.Unmarshal(m, &v)
	return v.Role
}

// HasContent reports whether a message has at least one content block. The API rejects
// non-final messages with empty content, so such messages must never be stored.
func HasContent(m Message) bool {
	var v struct {
		Content []json.RawMessage `json:"content"`
	}
	return json.Unmarshal(m, &v) == nil && len(v.Content) > 0
}
