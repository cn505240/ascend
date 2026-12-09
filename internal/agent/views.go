package agent

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/store"
	"github.com/cn505240/ascend/internal/store/db"
)

// ConversationMessage is a message rendered for people: its text, and any tool calls.
type ConversationMessage struct {
	Role      string    `json:"role"`
	Text      string    `json:"text,omitempty"`
	ToolCalls []string  `json:"tool_calls,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// ConversationView is a conversation's readable history.
type ConversationView struct {
	ID            uuid.UUID             `json:"id"`
	CreatedAt     time.Time             `json:"created_at"`
	UpdatedAt     time.Time             `json:"updated_at"`
	Messages      []ConversationMessage `json:"messages"`
	PendingAction *PendingActionView    `json:"pending_action"`
}

// Conversation returns one of the caller's conversations.
func (a *Agent) Conversation(ctx context.Context, p app.Principal, id uuid.UUID) (ConversationView, error) {
	c, err := a.conversation(ctx, p, id)
	if err != nil {
		return ConversationView{}, err
	}
	q := a.st.Q(ctx)
	rows, err := q.ListMessages(ctx, id)
	if err != nil {
		return ConversationView{}, err
	}
	v := ConversationView{ID: c.ID, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, Messages: []ConversationMessage{}}
	for _, r := range rows {
		var msg struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
				Name string `json:"name"`
			} `json:"content"`
		}
		_ = json.Unmarshal(r.Content, &msg)
		cm := ConversationMessage{Role: r.Role, CreatedAt: r.CreatedAt}
		var text []string
		for _, b := range msg.Content {
			switch b.Type {
			case "text":
				text = append(text, b.Text)
			case "tool_use":
				cm.ToolCalls = append(cm.ToolCalls, b.Name)
			}
		}
		cm.Text = strings.Join(text, "\n")
		if cm.Text == "" && len(cm.ToolCalls) == 0 {
			continue // tool results and thinking-only messages
		}
		v.Messages = append(v.Messages, cm)
	}
	pa, err := q.GetOpenPendingAction(ctx, id)
	if err == nil && a.svc.Now().Before(pa.ExpiresAt) {
		v.PendingAction = pendingView(pa)
	} else if err != nil && !store.IsNotFound(err) {
		return ConversationView{}, err
	}
	return v, nil
}

func pendingView(pa db.AgentPendingAction) *PendingActionView {
	var stored struct {
		Summary string          `json:"summary"`
		Detail  json.RawMessage `json:"detail"`
	}
	_ = json.Unmarshal(pa.Preview, &stored)
	return &PendingActionView{ID: pa.ID, Tool: pa.Tool, Preview: stored.Detail, ExpiresAt: pa.ExpiresAt, Summary: stored.Summary}
}

// TraceStep is one recorded model or tool call.
type TraceStep struct {
	Kind            string          `json:"kind"`
	Name            string          `json:"name"`
	Attempt         int             `json:"attempt"`
	DurationMs      int             `json:"duration_ms"`
	Input           json.RawMessage `json:"input,omitempty"`
	Output          json.RawMessage `json:"output,omitempty"`
	Error           *string         `json:"error,omitempty"`
	StopReason      *string         `json:"stop_reason,omitempty"`
	Reasoning       *string         `json:"reasoning,omitempty"`
	InputTokens     *int32          `json:"input_tokens,omitempty"`
	OutputTokens    *int32          `json:"output_tokens,omitempty"`
	CacheReadTokens *int32          `json:"cache_read_tokens,omitempty"`
	At              time.Time       `json:"at"`
}

// TraceTurn is one user message and everything the agent did for it.
type TraceTurn struct {
	TurnID      uuid.UUID   `json:"turn_id"`
	TraceID     string      `json:"trace_id"`
	UserMessage string      `json:"user_message"`
	StartedAt   time.Time   `json:"started_at"`
	Steps       []TraceStep `json:"steps"`
	ModelCalls  int         `json:"model_calls"`
	ToolCalls   int         `json:"tool_calls"`
	Failures    int         `json:"failures"`
	Retries     int         `json:"retries"`
}

// Trace returns a conversation's step log as a timeline of turns: user request, reasoning,
// tool calls, failures and retries.
func (a *Agent) Trace(ctx context.Context, p app.Principal, id uuid.UUID) ([]TraceTurn, error) {
	if _, err := a.conversation(ctx, p, id); err != nil {
		return nil, err
	}
	steps, err := a.st.Q(ctx).ListAgentSteps(ctx, id)
	if err != nil {
		return nil, err
	}
	turns := []TraceTurn{}
	index := map[uuid.UUID]int{}
	for _, s := range steps {
		i, ok := index[s.TurnID]
		if !ok {
			turns = append(turns, TraceTurn{TurnID: s.TurnID, TraceID: s.TraceID, StartedAt: s.CreatedAt, Steps: []TraceStep{}})
			i = len(turns) - 1
			index[s.TurnID] = i
		}
		t := &turns[i]
		if s.Kind == "llm_call" {
			t.ModelCalls++
			if s.Attempt > 1 {
				t.Retries++
			}
			var in struct {
				UserMessage string `json:"user_message"`
			}
			if json.Unmarshal(s.Input, &in) == nil && in.UserMessage != "" {
				t.UserMessage = in.UserMessage
			}
		} else {
			t.ToolCalls++
		}
		if s.Error != nil {
			t.Failures++
		}
		t.Steps = append(t.Steps, TraceStep{Kind: s.Kind, Name: s.Name, Attempt: int(s.Attempt), DurationMs: int(s.DurationMs),
			Input: s.Input, Output: s.Output, Error: s.Error, StopReason: s.StopReason, Reasoning: s.ThinkingSummary,
			InputTokens: s.InputTokens, OutputTokens: s.OutputTokens, CacheReadTokens: s.CacheReadTokens, At: s.CreatedAt})
	}
	return turns, nil
}
