package httpapi

import (
	"context"
	"net/http"

	"github.com/cn505240/ascend/internal/app"
)

var errAgentDisabled = &app.Error{Code: "upstream_unavailable", Status: http.StatusServiceUnavailable,
	Detail: "the assistant is not configured on this server (set ANTHROPIC_API_KEY)"}

func (s *Server) AgentChat(ctx context.Context, req AgentChatRequestObject) (AgentChatResponseObject, error) {
	if s.agent == nil {
		return nil, errAgentDisabled
	}
	out, err := s.agent.Chat(ctx, principal(ctx), *req.Body)
	if err != nil {
		return nil, err
	}
	return AgentChat200JSONResponse(out), nil
}

func (s *Server) GetConversation(ctx context.Context, req GetConversationRequestObject) (GetConversationResponseObject, error) {
	if s.agent == nil {
		return nil, errAgentDisabled
	}
	v, err := s.agent.Conversation(ctx, principal(ctx), req.ConversationId)
	if err != nil {
		return nil, err
	}
	return GetConversation200JSONResponse(v), nil
}

func (s *Server) GetConversationTrace(ctx context.Context, req GetConversationTraceRequestObject) (GetConversationTraceResponseObject, error) {
	if s.agent == nil {
		return nil, errAgentDisabled
	}
	turns, err := s.agent.Trace(ctx, principal(ctx), req.ConversationId)
	if err != nil {
		return nil, err
	}
	return GetConversationTrace200JSONResponse{Turns: turns}, nil
}
