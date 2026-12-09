package app

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/cn505240/ascend/internal/store/db"
)

type ctxKey int

const (
	sourceKey ctxKey = iota
	traceKey
)

// Source says where an action came from, for the audit trail.
type Source struct {
	Kind           string // "api" or "agent"
	ConversationID *uuid.UUID
}

// WithAgentSource marks actions in ctx as made by the agent in a conversation.
func WithAgentSource(ctx context.Context, conversationID uuid.UUID) context.Context {
	return context.WithValue(ctx, sourceKey, Source{Kind: "agent", ConversationID: &conversationID})
}

// WithTraceID attaches a trace ID that audit events record.
func WithTraceID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, traceKey, id)
}

// TraceID returns the trace ID in ctx, or "".
func TraceID(ctx context.Context) string {
	id, _ := ctx.Value(traceKey).(string)
	return id
}

func sourceOf(ctx context.Context) Source {
	if s, ok := ctx.Value(sourceKey).(Source); ok {
		return s
	}
	return Source{Kind: "api"}
}

type auditEvent struct {
	Actor      *uuid.UUID
	OnBehalfOf *uuid.UUID
	Action     string
	EntityType string
	EntityID   uuid.UUID
	RequestID  *uuid.UUID
	Before     any
	After      any
}

// record writes an audit event in the caller's transaction.
func (s *Service) record(ctx context.Context, q *db.Queries, e auditEvent) error {
	src := sourceOf(ctx)
	return q.InsertAuditEvent(ctx, db.InsertAuditEventParams{
		OccurredAt:     s.Now(),
		ActorID:        e.Actor,
		OnBehalfOfID:   e.OnBehalfOf,
		Source:         src.Kind,
		ConversationID: src.ConversationID,
		Action:         e.Action,
		EntityType:     e.EntityType,
		EntityID:       e.EntityID,
		RequestID:      e.RequestID,
		Before:         toJSON(e.Before),
		After:          toJSON(e.After),
		TraceID:        TraceID(ctx),
	})
}

func toJSON(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

func ptr[T any](v T) *T { return &v }
