// Package agent is the natural-language assistant. It runs a tool-calling loop over the same
// app services the REST API uses, as the calling user. Writes are never executed by the model:
// write tools create a pending action that only the user's structured confirmation executes.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/llm"
	"github.com/cn505240/ascend/internal/store"
	"github.com/cn505240/ascend/internal/store/db"
)

// Config tunes the agent's limits.
type Config struct {
	TurnsPerHour int           // per user; default 30
	MaxToolCalls int           // per turn; default 8
	TurnTimeout  time.Duration // default 90s
	MaxAttempts  int           // model call attempts; default 3
	ActionTTL    time.Duration // how long a pending action can be confirmed; default 15m
}

// Agent runs conversations.
type Agent struct {
	svc   *app.Service
	st    *store.Store
	model llm.Model
	cfg   Config
	sleep func(time.Duration)
}

// New returns an Agent.
func New(svc *app.Service, st *store.Store, model llm.Model, cfg Config) *Agent {
	if cfg.TurnsPerHour == 0 {
		cfg.TurnsPerHour = 30
	}
	if cfg.MaxToolCalls == 0 {
		cfg.MaxToolCalls = 8
	}
	if cfg.TurnTimeout == 0 {
		cfg.TurnTimeout = 90 * time.Second
	}
	if cfg.MaxAttempts == 0 {
		cfg.MaxAttempts = 3
	}
	if cfg.ActionTTL == 0 {
		cfg.ActionTTL = 15 * time.Minute
	}
	return &Agent{svc: svc, st: st, model: model, cfg: cfg, sleep: time.Sleep}
}

// WithoutBackoff makes retries immediate, for tests.
func (a *Agent) WithoutBackoff() *Agent { a.sleep = func(time.Duration) {}; return a }

// ChatInput is one call to POST /agent/chat: a message, or a confirmation.
type ChatInput struct {
	ConversationID  *uuid.UUID `json:"conversation_id,omitempty"`
	Message         string     `json:"message,omitempty"`
	ConfirmActionID *uuid.UUID `json:"confirm_action_id,omitempty"`
}

// PendingActionView is a write waiting for the user's confirmation.
type PendingActionView struct {
	ID        uuid.UUID       `json:"id"`
	Tool      string          `json:"tool"`
	Summary   string          `json:"summary"`
	Preview   json.RawMessage `json:"preview"`
	ExpiresAt time.Time       `json:"expires_at"`
}

// ToolCallSummary says what a tool call in this turn did.
type ToolCallSummary struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, error, awaiting_confirmation
}

// ChatOutput is the agent's reply.
type ChatOutput struct {
	ConversationID uuid.UUID          `json:"conversation_id"`
	Reply          string             `json:"reply"`
	PendingAction  *PendingActionView `json:"pending_action"`
	ToolCalls      []ToolCallSummary  `json:"tool_calls"`
}

func errorf(code string, status int, format string, args ...any) *app.Error {
	return &app.Error{Code: code, Status: status, Detail: fmt.Sprintf(format, args...)}
}

// Chat runs one turn: a user message, or the confirmation of a pending action.
func (a *Agent) Chat(ctx context.Context, p app.Principal, in ChatInput) (ChatOutput, error) {
	msg := strings.TrimSpace(in.Message)
	switch {
	case msg != "" && in.ConfirmActionID != nil:
		return ChatOutput{}, errorf(app.CodeValidation, 422, "send either message or confirm_action_id, not both")
	case in.ConfirmActionID != nil:
		if in.ConversationID == nil {
			return ChatOutput{}, errorf(app.CodeValidation, 422, "conversation_id is required to confirm an action")
		}
		return a.confirm(ctx, p, *in.ConversationID, *in.ConfirmActionID)
	case msg == "":
		return ChatOutput{}, errorf(app.CodeValidation, 422, "message is required")
	}
	return a.turn(ctx, p, in.ConversationID, msg)
}

func (a *Agent) conversation(ctx context.Context, p app.Principal, id uuid.UUID) (db.AgentConversation, error) {
	c, err := a.st.Q(ctx).GetConversation(ctx, id)
	if err != nil || c.UserID != p.UserID {
		if err == nil || store.IsNotFound(err) {
			return db.AgentConversation{}, errorf(app.CodeNotFound, http.StatusNotFound, "conversation not found")
		}
		return db.AgentConversation{}, err
	}
	return c, nil
}

// turnState accumulates one turn's work.
type turnState struct {
	id        uuid.UUID
	conv      uuid.UUID
	user      app.Principal
	seq       int32
	toolCalls []ToolCallSummary
	pending   *PendingActionView
	messages  []llm.Message // new messages, persisted when the turn completes
}

func (a *Agent) turn(ctx context.Context, p app.Principal, convID *uuid.UUID, text string) (ChatOutput, error) {
	q := a.st.Q(ctx)
	now := a.svc.Now()
	turns, err := q.CountTurnsSince(ctx, db.CountTurnsSinceParams{UserID: p.UserID, CreatedAt: now.Add(-time.Hour)})
	if err != nil {
		return ChatOutput{}, err
	}
	if int(turns) >= a.cfg.TurnsPerHour {
		return ChatOutput{}, errorf("rate_limited", http.StatusTooManyRequests,
			"you've reached the limit of %d assistant messages per hour; try again later", a.cfg.TurnsPerHour)
	}

	var history []llm.Message
	if convID == nil {
		id := uuid.Must(uuid.NewV7())
		if err := q.InsertConversation(ctx, db.InsertConversationParams{ID: id, UserID: p.UserID, CreatedAt: now}); err != nil {
			return ChatOutput{}, err
		}
		convID = &id
	} else {
		if _, err := a.conversation(ctx, p, *convID); err != nil {
			return ChatOutput{}, err
		}
		rows, err := q.ListMessages(ctx, *convID)
		if err != nil {
			return ChatOutput{}, err
		}
		for _, r := range rows {
			history = append(history, llm.Message(r.Content))
		}
	}

	ts := &turnState{id: uuid.Must(uuid.NewV7()), conv: *convID, user: p, toolCalls: []ToolCallSummary{}}
	ctx = app.WithAgentSource(ctx, *convID)
	tctx, cancel := context.WithTimeout(ctx, a.cfg.TurnTimeout)
	defer cancel()

	reply, err := a.loop(tctx, ts, history, text)
	if err == nil {
		err = a.persist(ctx, ts)
	}
	if err != nil {
		// A failed turn leaves no messages behind, so the action it staged (if any) must go too.
		if ts.pending != nil {
			if cerr := a.cancelAction(context.WithoutCancel(ctx), p, *convID, ts.pending.ID, "the turn that proposed it failed"); cerr != nil {
				slog.ErrorContext(ctx, "cancelling the action of a failed turn", "err", cerr)
			}
		}
		var ae *llm.APIError
		if errors.As(err, &ae) || errors.Is(err, context.DeadlineExceeded) {
			slog.WarnContext(ctx, "agent turn failed", "err", err, "conversation_id", *convID)
			return ChatOutput{}, errorf("upstream_unavailable", http.StatusServiceUnavailable,
				"the assistant is unavailable right now; please try again (conversation %s)", *convID)
		}
		return ChatOutput{}, err
	}
	out := ChatOutput{ConversationID: *convID, Reply: reply, PendingAction: ts.pending, ToolCalls: ts.toolCalls}
	if out.PendingAction == nil {
		// An action proposed earlier is still confirmable; keep showing it.
		if out.PendingAction, err = a.openAction(ctx, *convID); err != nil {
			return ChatOutput{}, err
		}
	}
	return out, nil
}

// openAction returns the conversation's unexpired, unconfirmed action, if any.
func (a *Agent) openAction(ctx context.Context, convID uuid.UUID) (*PendingActionView, error) {
	pa, err := a.st.Q(ctx).GetOpenPendingAction(ctx, convID)
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !a.svc.Now().Before(pa.ExpiresAt) {
		return nil, nil
	}
	return pendingView(pa), nil
}

func (a *Agent) persist(ctx context.Context, ts *turnState) error {
	return a.st.InTx(ctx, func(q *db.Queries) error {
		// Serialise writers to this conversation's history.
		if _, err := q.LockConversation(ctx, ts.conv); err != nil {
			return err
		}
		seq, err := q.NextMessageSeq(ctx, ts.conv)
		if err != nil {
			return err
		}
		now := a.svc.Now()
		for i, m := range ts.messages {
			if err := q.InsertMessage(ctx, db.InsertMessageParams{ID: uuid.Must(uuid.NewV7()), ConversationID: ts.conv,
				Seq: seq + int32(i), Role: llm.Role(m), Content: json.RawMessage(m), CreatedAt: now}); err != nil {
				return err
			}
		}
		return q.TouchConversation(ctx, db.TouchConversationParams{ID: ts.conv, UpdatedAt: now})
	})
}

// loop runs the model until it answers, calling tools along the way.
func (a *Agent) loop(ctx context.Context, ts *turnState, history []llm.Message, text string) (string, error) {
	tools := toolsFor(ts.user)
	specs := make([]llm.Tool, len(tools))
	byName := map[string]tool{}
	for i, t := range tools {
		specs[i] = llm.Tool{Name: t.name, Description: t.description, InputSchema: t.schema}
		byName[t.name] = t
	}
	add := func(m llm.Message) {
		history = append(history, m)
		ts.messages = append(ts.messages, m)
	}
	add(llm.UserText(text))
	calls := 0
	for {
		resp, err := a.send(ctx, ts, llm.Request{System: systemPrompt, Context: userContext(ts.user, a.svc.Now()),
			Tools: specs, Messages: history}, text)
		if err != nil {
			return "", err
		}
		if llm.HasContent(resp.Message) {
			add(resp.Message)
		}
		switch resp.StopReason {
		case llm.StopToolUse:
		case llm.StopRefusal:
			return a.finishWith(ts, "I can't help with that request. If you think this is a mistake, try rephrasing it."), nil
		case llm.StopMaxTokens:
			if len(resp.ToolUses) == 0 {
				return a.finishWith(ts, strings.TrimSpace(resp.Text+"\n\n(My reply was cut short; ask me to continue.)")), nil
			}
		case llm.StopPauseTurn:
			continue
		default:
			if strings.TrimSpace(resp.Text) == "" {
				return a.finishWith(ts, "Done."), nil
			}
			return resp.Text, nil
		}

		results := make([]llm.ToolResult, 0, len(resp.ToolUses))
		for _, use := range resp.ToolUses {
			calls++
			if calls > a.cfg.MaxToolCalls {
				results = append(results, llm.ToolResult{ToolUseID: use.ID, IsError: true,
					Content: `{"error":"tool_limit","detail":"tool call limit for this turn reached"}`})
				ts.toolCalls = append(ts.toolCalls, ToolCallSummary{Name: use.Name, Status: "error"})
				continue
			}
			results = append(results, a.runTool(ctx, ts, byName, use))
		}
		add(llm.ToolResults(results))
		if calls >= a.cfg.MaxToolCalls {
			return a.finishWith(ts, "I've reached my limit of steps for one message. Tell me how you'd like to continue."), nil
		}
	}
}

// finishWith ends a turn with a fixed reply. It is recorded in history unless the model's own
// assistant message already ends the turn, so roles keep alternating.
func (a *Agent) finishWith(ts *turnState, reply string) string {
	if n := len(ts.messages); n == 0 || llm.Role(ts.messages[n-1]) != "assistant" {
		ts.messages = append(ts.messages, llm.AssistantText(reply))
	}
	return reply
}

// cancelAction cancels one unconfirmed action, if it's still open, and audits it.
func (a *Agent) cancelAction(ctx context.Context, p app.Principal, convID, actionID uuid.UUID, reason string) error {
	ctx = app.WithAgentSource(ctx, convID)
	return a.st.WithTx(ctx, func(ctx context.Context, q *db.Queries) error {
		now := a.svc.Now()
		cancelled, err := q.CancelPendingAction(ctx, db.CancelPendingActionParams{ID: actionID, ResolvedAt: &now})
		if err != nil {
			return err
		}
		for _, id := range cancelled {
			if err := a.svc.RecordAgentEvent(ctx, p, "agent_action.cancelled", id, map[string]any{"reason": reason}); err != nil {
				return err
			}
		}
		return nil
	})
}

// send calls the model with retries, recording every attempt in the step log.
func (a *Agent) send(ctx context.Context, ts *turnState, req llm.Request, userText string) (llm.Response, error) {
	var lastErr error
	for attempt := 1; attempt <= a.cfg.MaxAttempts; attempt++ {
		start := time.Now()
		resp, err := a.model.Send(ctx, req)
		input := map[string]any{"messages": len(req.Messages)}
		if len(req.Messages) > 0 && attempt == 1 && isFirstCall(ts) {
			input["user_message"] = userText
		}
		step := db.InsertAgentStepParams{Kind: "llm_call", Name: "model", Input: toJSON(input), Attempt: int32(attempt),
			DurationMs: int32(time.Since(start).Milliseconds())}
		if err != nil {
			step.Error = ptr(err.Error())
			a.recordStep(ctx, ts, step)
			lastErr = err
			if !llm.IsRetryable(err) || ctx.Err() != nil {
				return llm.Response{}, err
			}
			a.sleep(backoff(attempt))
			continue
		}
		uses := make([]map[string]any, len(resp.ToolUses))
		for i, u := range resp.ToolUses {
			uses[i] = map[string]any{"name": u.Name, "input": u.Input}
		}
		step.Name = resp.Model
		step.Output = toJSON(map[string]any{"text": resp.Text, "tool_uses": uses})
		step.StopReason = ptr(resp.StopReason)
		step.ThinkingSummary = nonEmpty(resp.Thinking)
		step.InputTokens, step.OutputTokens = ptr(int32(resp.Usage.InputTokens)), ptr(int32(resp.Usage.OutputTokens))
		step.CacheReadTokens = ptr(int32(resp.Usage.CacheReadTokens))
		a.recordStep(ctx, ts, step)
		return resp, nil
	}
	return llm.Response{}, lastErr
}

func isFirstCall(ts *turnState) bool { return ts.seq == 0 }

func backoff(attempt int) time.Duration {
	base := time.Duration(500*(1<<(attempt-1))) * time.Millisecond
	return base + time.Duration(rand.Int64N(int64(base/2)))
}

// runTool executes a read tool, or stages a write tool as a pending action.
func (a *Agent) runTool(ctx context.Context, ts *turnState, tools map[string]tool, use llm.ToolUse) llm.ToolResult {
	start := time.Now()
	step := db.InsertAgentStepParams{Kind: "tool_call", Name: use.Name, Input: use.Input}
	finish := func(status string, content any, isErr bool) llm.ToolResult {
		out := toJSON(content)
		step.Output = out
		step.DurationMs = int32(time.Since(start).Milliseconds())
		if isErr {
			step.Error = ptr(string(out))
		}
		a.recordStep(ctx, ts, step)
		ts.toolCalls = append(ts.toolCalls, ToolCallSummary{Name: use.Name, Status: status})
		return llm.ToolResult{ToolUseID: use.ID, Content: string(out), IsError: isErr}
	}

	t, ok := tools[use.Name]
	if !ok {
		return finish("error", map[string]any{"error": "unknown_tool", "detail": "no tool named " + use.Name}, true)
	}
	if !t.isWrite() {
		out, err := t.read(ctx, a.svc, ts.user, use.Input)
		if err != nil {
			return finish("error", toolError(err), true)
		}
		return finish("ok", out, false)
	}

	if ts.pending != nil {
		return finish("error", map[string]any{"error": "one_action_at_a_time",
			"detail": "an action is already waiting for the user's confirmation; wait for it before proposing another"}, true)
	}
	summary, preview, err := t.prepare(ctx, a.svc, ts.user, use.Input)
	if err != nil {
		return finish("error", toolError(err), true)
	}
	now := a.svc.Now()
	action := PendingActionView{ID: uuid.Must(uuid.NewV7()), Tool: use.Name, Summary: summary, Preview: toJSON(preview),
		ExpiresAt: now.Add(a.cfg.ActionTTL)}
	err = a.st.WithTx(ctx, func(ctx context.Context, q *db.Queries) error {
		// An open action from an earlier turn stays confirmable until now: proposing a new one
		// replaces it.
		superseded, err := q.CancelOpenPendingActions(ctx, db.CancelOpenPendingActionsParams{ConversationID: ts.conv, ResolvedAt: &now})
		if err != nil {
			return err
		}
		for _, id := range superseded {
			if err := a.svc.RecordAgentEvent(ctx, ts.user, "agent_action.cancelled", id,
				map[string]any{"reason": "superseded by a newer proposal"}); err != nil {
				return err
			}
		}
		if err := q.InsertPendingAction(ctx, db.InsertPendingActionParams{ID: action.ID, ConversationID: ts.conv,
			UserID: ts.user.UserID, Tool: use.Name, Args: use.Input, ExpiresAt: action.ExpiresAt,
			Preview:   toJSON(map[string]any{"summary": summary, "detail": preview}),
			CreatedAt: now}); err != nil {
			return err
		}
		return a.svc.RecordAgentEvent(ctx, ts.user, "agent_action.proposed", action.ID,
			map[string]any{"tool": use.Name, "summary": summary, "args": use.Input})
	})
	if err != nil {
		return finish("error", toolError(err), true)
	}
	ts.pending = &action
	return finish("awaiting_confirmation", map[string]any{
		"status":    "awaiting_confirmation",
		"action_id": action.ID,
		"summary":   summary,
		"preview":   preview,
		"note": "Nothing has happened yet. Tell the user what will happen and ask them to confirm with the " +
			"confirm control. Don't say it is done.",
	}, false)
}

func toolError(err error) map[string]any {
	if e, ok := app.AsError(err); ok {
		out := map[string]any{"error": e.Code, "detail": e.Detail}
		if len(e.Errors) > 0 {
			out["errors"] = e.Errors
		}
		if len(e.Unroutable) > 0 {
			out["unroutable"] = e.Unroutable
		}
		return out
	}
	slog.Error("agent tool failed", "err", err)
	return map[string]any{"error": "internal", "detail": "the tool failed unexpectedly"}
}

func (a *Agent) recordStep(ctx context.Context, ts *turnState, step db.InsertAgentStepParams) {
	step.ID = uuid.Must(uuid.NewV7())
	step.ConversationID = ts.conv
	step.UserID = ts.user.UserID
	step.TurnID = ts.id
	step.Seq = ts.seq
	step.TraceID = app.TraceID(ctx)
	step.CreatedAt = a.svc.Now()
	ts.seq++
	// The step log must survive a cancelled turn.
	if err := a.st.Q(ctx).InsertAgentStep(context.WithoutCancel(ctx), step); err != nil {
		slog.ErrorContext(ctx, "recording agent step", "err", err)
	}
}

// confirm executes a pending action. The business write, the action's new status, the history
// entries and the audit events commit in one transaction, so a retried or concurrent confirm
// can never run the write twice: it waits on the row lock and returns the stored result.
func (a *Agent) confirm(ctx context.Context, p app.Principal, convID, actionID uuid.UUID) (ChatOutput, error) {
	if _, err := a.conversation(ctx, p, convID); err != nil {
		return ChatOutput{}, err
	}
	ctx = app.WithAgentSource(ctx, convID)
	out := ChatOutput{ConversationID: convID, ToolCalls: []ToolCallSummary{}}
	var expired bool
	err := a.st.WithTx(ctx, func(ctx context.Context, q *db.Queries) error {
		// Same lock order as persist: the conversation, then the action.
		if _, err := q.LockConversation(ctx, convID); err != nil {
			return err
		}
		pa, err := q.LockPendingAction(ctx, actionID)
		if err != nil || pa.ConversationID != convID || pa.UserID != p.UserID {
			if err == nil || store.IsNotFound(err) {
				return errorf(app.CodeNotFound, http.StatusNotFound, "action not found")
			}
			return err
		}
		now := a.svc.Now()
		switch {
		case pa.Status == "executed" || pa.Status == "failed":
			var stored struct {
				Reply string `json:"reply"`
			}
			_ = json.Unmarshal(pa.Result, &stored)
			out.Reply = stored.Reply
			return nil
		case pa.Status != "pending":
			return errorf("action_not_pending", http.StatusConflict, "this action was %s and can no longer be confirmed", pa.Status)
		case now.After(pa.ExpiresAt):
			expired = true
			if err := q.ResolvePendingAction(ctx, db.ResolvePendingActionParams{ID: pa.ID, Status: "expired", ResolvedAt: &now}); err != nil {
				return err
			}
			return a.svc.RecordAgentEvent(ctx, p, "agent_action.expired", pa.ID, nil)
		}

		var t tool
		for _, candidate := range allTools {
			if candidate.name == pa.Tool {
				t = candidate
			}
		}
		if t.execute == nil {
			return fmt.Errorf("pending action %s names unknown tool %q", pa.ID, pa.Tool)
		}
		// The use case joins this transaction (as a savepoint, so a refusal like task_not_open
		// leaves the rest of the transaction usable).
		status, call := "executed", "ok"
		reply, result, err := t.execute(ctx, a.svc, p, pa.Args)
		if err != nil {
			e, ok := app.AsError(err)
			if !ok {
				return err
			}
			status, call = "failed", "error"
			reply = "I couldn't do that: " + e.Detail
			result = toolError(err)
		}
		if err := q.ResolvePendingAction(ctx, db.ResolvePendingActionParams{ID: pa.ID, Status: status,
			Result: toJSON(map[string]any{"reply": reply, "result": result}), ResolvedAt: &now}); err != nil {
			return err
		}
		seq, err := q.NextMessageSeq(ctx, convID)
		if err != nil {
			return err
		}
		// The note is fixed text: the reply quotes other users' content (e.g. request titles) and
		// belongs in the assistant message, never in a user-role message.
		note := llm.UserText(fmt.Sprintf("[The user confirmed pending action %s (%s); it %s. The outcome follows.]", pa.ID, pa.Tool, status))
		for i, m := range []llm.Message{note, llm.AssistantText(reply)} {
			if err := q.InsertMessage(ctx, db.InsertMessageParams{ID: uuid.Must(uuid.NewV7()), ConversationID: convID,
				Seq: seq + int32(i), Role: llm.Role(m), Content: json.RawMessage(m), CreatedAt: now}); err != nil {
				return err
			}
		}
		out.Reply = reply
		out.ToolCalls = append(out.ToolCalls, ToolCallSummary{Name: pa.Tool, Status: call})
		return a.svc.RecordAgentEvent(ctx, p, "agent_action."+status, pa.ID, map[string]any{"tool": pa.Tool, "reply": reply})
	})
	if err != nil {
		return ChatOutput{}, err
	}
	if expired {
		return ChatOutput{}, errorf("action_expired", http.StatusConflict, "this action expired; ask again to get a fresh one")
	}
	return out, nil
}

func toJSON(v any) json.RawMessage {
	if raw, ok := v.(json.RawMessage); ok {
		return raw
	}
	// Tool results are read by the model, so keep them literal: no HTML escaping of <, > and &.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return json.RawMessage(`null`)
	}
	return bytes.TrimSpace(buf.Bytes())
}

func ptr[T any](v T) *T { return &v }

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
