package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/packages/param"
)

// Claude calls the Anthropic Messages API.
type Claude struct {
	client   anthropic.Client
	model    string
	effort   string
	fallback bool
}

// ClaudeConfig configures the Claude adapter.
type ClaudeConfig struct {
	APIKey string
	Model  string // e.g. claude-opus-5-5
	Effort string // low, medium, high, xhigh, max
	// RefusalFallback opts into server-side fallbacks, so a safety decline is retried on
	// Anthropic's recommended fallback model instead of ending the turn.
	RefusalFallback bool
	// Options are extra client options, e.g. a base URL for tests.
	Options []option.RequestOption
}

// NewClaude returns a Claude adapter. The SDK's own retries are disabled: the agent retries
// itself so each attempt is recorded in the step log.
func NewClaude(cfg ClaudeConfig) *Claude {
	opts := append([]option.RequestOption{option.WithAPIKey(cfg.APIKey), option.WithMaxRetries(0)}, cfg.Options...)
	return &Claude{client: anthropic.NewClient(opts...), model: cfg.Model, effort: cfg.Effort, fallback: cfg.RefusalFallback}
}

// Send makes one Messages API call.
func (c *Claude) Send(ctx context.Context, req Request) (Response, error) {
	tools := make([]anthropic.ToolUnionParam, len(req.Tools))
	for i, t := range req.Tools {
		schema := anthropic.ToolInputSchemaParam{Properties: t.InputSchema["properties"]}
		if r, ok := t.InputSchema["required"].([]string); ok {
			schema.Required = r
		}
		tools[i] = anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{
			Name: t.Name, Description: anthropic.String(t.Description), InputSchema: schema}}
	}
	messages := make([]anthropic.MessageParam, len(req.Messages))
	for i, m := range req.Messages {
		messages[i] = param.Override[anthropic.MessageParam](json.RawMessage(m))
	}
	system := []anthropic.TextBlockParam{{Text: req.System, CacheControl: anthropic.NewCacheControlEphemeralParam()}}
	if req.Context != "" {
		system = append(system, anthropic.TextBlockParam{Text: req.Context})
	}
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(c.model),
		MaxTokens: 16000,
		System:    system,
		Tools:     tools,
		Messages:  messages,
		Thinking: anthropic.ThinkingConfigParamUnion{OfAdaptive: &anthropic.ThinkingConfigAdaptiveParam{
			Display: anthropic.ThinkingConfigAdaptiveDisplaySummarized}},
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(c.effort)},
	}
	var opts []option.RequestOption
	if c.fallback {
		opts = append(opts, option.WithHeaderAdd("anthropic-beta", "server-side-fallback-2026-07-01"),
			option.WithJSONSet("fallbacks", "default"))
	}
	msg, err := c.client.Messages.New(ctx, params, opts...)
	if err != nil {
		return Response{}, classify(err)
	}
	return parse(msg)
}

func classify(err error) error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		s := apiErr.StatusCode
		return &APIError{Status: s, Err: err,
			Retryable: s == http.StatusTooManyRequests || s == http.StatusRequestTimeout || s == 529 || s >= 500}
	}
	if errors.Is(err, context.Canceled) {
		return &APIError{Err: err}
	}
	// Connection errors and timeouts.
	return &APIError{Err: err, Retryable: true}
}

func parse(msg *anthropic.Message) (Response, error) {
	var raw struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal([]byte(msg.RawJSON()), &raw); err != nil {
		return Response{}, fmt.Errorf("decoding response: %w", err)
	}
	content := raw.Content
	if len(content) == 0 || string(content) == "null" {
		content = json.RawMessage("[]")
	}
	assistant, err := json.Marshal(map[string]any{"role": "assistant", "content": content})
	if err != nil {
		return Response{}, err
	}
	out := Response{Message: assistant, StopReason: string(msg.StopReason), Model: string(msg.Model),
		Usage: Usage{InputTokens: msg.Usage.InputTokens, OutputTokens: msg.Usage.OutputTokens,
			CacheReadTokens: msg.Usage.CacheReadInputTokens}}
	var text, thinking []string
	for _, block := range msg.Content {
		switch b := block.AsAny().(type) {
		case anthropic.TextBlock:
			text = append(text, b.Text)
		case anthropic.ThinkingBlock:
			if b.Thinking != "" {
				thinking = append(thinking, b.Thinking)
			}
		case anthropic.ToolUseBlock:
			out.ToolUses = append(out.ToolUses, ToolUse{ID: b.ID, Name: b.Name, Input: json.RawMessage(b.JSON.Input.Raw())})
		}
	}
	out.Text = strings.Join(text, "\n")
	out.Thinking = strings.Join(thinking, "\n")
	return out, nil
}
