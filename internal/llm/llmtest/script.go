// Package llmtest provides a scripted model for deterministic agent tests: each call returns the
// next scripted response, so a test reads like a transcript.
package llmtest

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/cn505240/ascend/internal/llm"
)

// Step is one scripted model call.
type Step struct {
	// Check, if set, inspects the request (e.g. the tool results the agent sent back).
	Check func(t testing.TB, req llm.Request)
	Resp  llm.Response
	Err   error
}

// Script is a llm.Model that plays back steps in order.
type Script struct {
	t     testing.TB
	mu    sync.Mutex
	steps []Step
	Calls []llm.Request
}

// New returns a script that fails the test if it runs out of steps.
func New(t testing.TB, steps ...Step) *Script { return &Script{t: t, steps: steps} }

// Add appends steps, e.g. for the next turn of a conversation.
func (s *Script) Add(steps ...Step) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps = append(s.steps, steps...)
}

// Remaining reports how many steps haven't been played.
func (s *Script) Remaining() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.steps)
}

// Send implements llm.Model.
func (s *Script) Send(_ context.Context, req llm.Request) (llm.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, req)
	if len(s.steps) == 0 {
		s.t.Errorf("unexpected model call #%d", len(s.Calls))
		return llm.Response{}, fmt.Errorf("script exhausted")
	}
	step := s.steps[0]
	s.steps = s.steps[1:]
	if step.Check != nil {
		step.Check(s.t, req)
	}
	return step.Resp, step.Err
}

var nextID int
var idMu sync.Mutex

func toolUseID() string {
	idMu.Lock()
	defer idMu.Unlock()
	nextID++
	return fmt.Sprintf("toolu_%04d", nextID)
}

// Reply is a final text answer.
func Reply(text string) Step {
	return Step{Resp: response(llm.StopEndTurn, text, nil)}
}

// Call is a single tool call with optional preceding text.
func Call(name string, input any) Step {
	return Calls(Use(name, input))
}

// Use is one tool call, for Calls.
func Use(name string, input any) llm.ToolUse {
	b, err := json.Marshal(input)
	if err != nil {
		panic(err)
	}
	return llm.ToolUse{ID: toolUseID(), Name: name, Input: b}
}

// Calls is several tool calls in one response.
func Calls(uses ...llm.ToolUse) Step {
	return Step{Resp: response(llm.StopToolUse, "", uses)}
}

// Fail is a failed call.
func Fail(status int, retryable bool) Step {
	return Step{Err: &llm.APIError{Status: status, Retryable: retryable, Err: fmt.Errorf("scripted %d", status)}}
}

// Stop is a response with a given stop reason and no content, e.g. a refusal.
func Stop(reason string) Step {
	return Step{Resp: response(reason, "", nil)}
}

// Empty is a response with no content blocks at all, which the API can return after tool results.
func Empty(stop string) Step {
	return Step{Resp: llm.Response{Message: []byte(`{"role":"assistant","content":[]}`), StopReason: stop, Model: "scripted"}}
}

// Then adds a request check to a step.
func (s Step) Then(check func(t testing.TB, req llm.Request)) Step {
	s.Check = check
	return s
}

func response(stop, text string, uses []llm.ToolUse) llm.Response {
	var blocks []any
	blocks = append(blocks, map[string]any{"type": "thinking", "thinking": "scripted reasoning", "signature": "sig"})
	if text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	for _, u := range uses {
		blocks = append(blocks, map[string]any{"type": "tool_use", "id": u.ID, "name": u.Name, "input": u.Input})
	}
	msg, _ := json.Marshal(map[string]any{"role": "assistant", "content": blocks})
	return llm.Response{Message: msg, StopReason: stop, Text: text, ToolUses: uses, Thinking: "scripted reasoning",
		Model: "scripted", Usage: llm.Usage{InputTokens: 10, OutputTokens: 5}}
}

// ToolResult is a tool result the agent sent back.
type ToolResult struct {
	ToolUseID string
	Text      string
	IsError   bool
}

// LastToolResults decodes the tool results in the request's final message.
func LastToolResults(t testing.TB, req llm.Request) []ToolResult {
	t.Helper()
	var msg struct {
		Content []struct {
			Type      string `json:"type"`
			ToolUseID string `json:"tool_use_id"`
			IsError   bool   `json:"is_error"`
			Content   []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"content"`
	}
	if err := json.Unmarshal(req.Messages[len(req.Messages)-1], &msg); err != nil {
		t.Fatalf("decoding last message: %v", err)
	}
	var out []ToolResult
	for _, b := range msg.Content {
		if b.Type == "tool_result" && len(b.Content) > 0 {
			out = append(out, ToolResult{ToolUseID: b.ToolUseID, Text: b.Content[0].Text, IsError: b.IsError})
		}
	}
	return out
}

// ToolNames lists the tools offered in a request.
func ToolNames(req llm.Request) []string {
	out := make([]string, len(req.Tools))
	for i, tool := range req.Tools {
		out[i] = tool.Name
	}
	return out
}
