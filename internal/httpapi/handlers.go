package httpapi

import (
	"context"
	"net/http"

	"github.com/cn505240/ascend/internal/app"
)

func page(limit *Limit, cursor *Cursor) app.Page {
	p := app.Page{}
	if limit != nil {
		p.Limit = *limit
	}
	if cursor != nil {
		p.Cursor = *cursor
	}
	return p
}

func nextCursor(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *Server) IssueDevToken(ctx context.Context, req IssueDevTokenRequestObject) (IssueDevTokenResponseObject, error) {
	if !s.devMode {
		return nil, &app.Error{Code: app.CodeNotFound, Status: http.StatusNotFound, Detail: "not found"}
	}
	p, err := s.svc.Authenticate(ctx, req.Body.UserId)
	if err != nil {
		return nil, err
	}
	token, exp, err := s.tokens.Issue(p.UserID)
	if err != nil {
		return nil, err
	}
	return IssueDevToken200JSONResponse{Token: token, ExpiresAt: exp}, nil
}

func (s *Server) Healthz(context.Context, HealthzRequestObject) (HealthzResponseObject, error) {
	return Healthz200Response{}, nil
}

func (s *Server) Readyz(ctx context.Context, _ ReadyzRequestObject) (ReadyzResponseObject, error) {
	if s.ready != nil {
		if err := s.ready(ctx); err != nil {
			return nil, &app.Error{Code: "unavailable", Status: http.StatusServiceUnavailable, Detail: "database unavailable"}
		}
	}
	return Readyz200Response{}, nil
}

func (s *Server) GetMe(ctx context.Context, _ GetMeRequestObject) (GetMeResponseObject, error) {
	v, err := s.svc.Me(ctx, principal(ctx))
	if err != nil {
		return nil, err
	}
	return GetMe200JSONResponse(v), nil
}

func (s *Server) FindUsers(ctx context.Context, req FindUsersRequestObject) (FindUsersResponseObject, error) {
	q := ""
	if req.Params.Q != nil {
		q = *req.Params.Q
	}
	items, err := s.svc.FindUsers(ctx, principal(ctx), q)
	if err != nil {
		return nil, err
	}
	return FindUsers200JSONResponse{Items: items}, nil
}

func (s *Server) FindGroups(ctx context.Context, req FindGroupsRequestObject) (FindGroupsResponseObject, error) {
	q := ""
	if req.Params.Q != nil {
		q = *req.Params.Q
	}
	items, err := s.svc.FindGroups(ctx, principal(ctx), q)
	if err != nil {
		return nil, err
	}
	return FindGroups200JSONResponse{Items: items}, nil
}

func (s *Server) ListTemplates(ctx context.Context, req ListTemplatesRequestObject) (ListTemplatesResponseObject, error) {
	inactive := req.Params.IncludeInactive != nil && *req.Params.IncludeInactive
	items, next, err := s.svc.ListTemplates(ctx, principal(ctx), inactive, page(req.Params.Limit, req.Params.Cursor))
	if err != nil {
		return nil, err
	}
	return ListTemplates200JSONResponse{Items: items, NextCursor: nextCursor(next)}, nil
}

func (s *Server) CreateTemplate(ctx context.Context, req CreateTemplateRequestObject) (CreateTemplateResponseObject, error) {
	v, err := s.svc.CreateTemplate(ctx, principal(ctx), *req.Body)
	if err != nil {
		return nil, err
	}
	return CreateTemplate201JSONResponse(v), nil
}

func (s *Server) GetTemplate(ctx context.Context, req GetTemplateRequestObject) (GetTemplateResponseObject, error) {
	v, err := s.svc.GetTemplate(ctx, principal(ctx), req.TemplateId)
	if err != nil {
		return nil, err
	}
	return GetTemplate200JSONResponse(v), nil
}

func (s *Server) CreateTemplateVersion(ctx context.Context, req CreateTemplateVersionRequestObject) (CreateTemplateVersionResponseObject, error) {
	v, err := s.svc.CreateVersion(ctx, principal(ctx), req.TemplateId, *req.Body)
	if err != nil {
		return nil, err
	}
	return CreateTemplateVersion201JSONResponse(v), nil
}

func (s *Server) GetTemplateVersion(ctx context.Context, req GetTemplateVersionRequestObject) (GetTemplateVersionResponseObject, error) {
	v, err := s.svc.GetVersion(ctx, principal(ctx), req.TemplateId, req.Version)
	if err != nil {
		return nil, err
	}
	return GetTemplateVersion200JSONResponse(v), nil
}

func (s *Server) DeactivateTemplate(ctx context.Context, req DeactivateTemplateRequestObject) (DeactivateTemplateResponseObject, error) {
	v, err := s.svc.SetTemplateActive(ctx, principal(ctx), req.TemplateId, false)
	if err != nil {
		return nil, err
	}
	return DeactivateTemplate200JSONResponse(v), nil
}

func (s *Server) ListRequests(ctx context.Context, req ListRequestsRequestObject) (ListRequestsResponseObject, error) {
	scope, state := app.ScopeMine, ""
	if req.Params.Scope != nil {
		scope = app.RequestScope(*req.Params.Scope)
	}
	if req.Params.State != nil {
		state = string(*req.Params.State)
	}
	items, next, err := s.svc.ListRequests(ctx, principal(ctx), scope, state, page(req.Params.Limit, req.Params.Cursor))
	if err != nil {
		return nil, err
	}
	return ListRequests200JSONResponse{Items: items, NextCursor: nextCursor(next)}, nil
}

func (s *Server) SubmitRequest(ctx context.Context, req SubmitRequestRequestObject) (SubmitRequestResponseObject, error) {
	v, err := s.svc.SubmitRequest(ctx, principal(ctx), *req.Body)
	if err != nil {
		return nil, err
	}
	return SubmitRequest201JSONResponse(v), nil
}

func (s *Server) GetRequest(ctx context.Context, req GetRequestRequestObject) (GetRequestResponseObject, error) {
	v, err := s.svc.GetRequest(ctx, principal(ctx), req.RequestId)
	if err != nil {
		return nil, err
	}
	return GetRequest200JSONResponse(v), nil
}

func (s *Server) GetRequestAudit(ctx context.Context, req GetRequestAuditRequestObject) (GetRequestAuditResponseObject, error) {
	items, next, err := s.svc.RequestAudit(ctx, principal(ctx), req.RequestId, page(req.Params.Limit, req.Params.Cursor))
	if err != nil {
		return nil, err
	}
	return GetRequestAudit200JSONResponse{Items: items, NextCursor: nextCursor(next)}, nil
}

func (s *Server) WithdrawRequest(ctx context.Context, req WithdrawRequestRequestObject) (WithdrawRequestResponseObject, error) {
	v, err := s.svc.WithdrawRequest(ctx, principal(ctx), req.RequestId)
	if err != nil {
		return nil, err
	}
	return WithdrawRequest200JSONResponse(v), nil
}

func (s *Server) ListTasks(ctx context.Context, req ListTasksRequestObject) (ListTasksResponseObject, error) {
	items, next, err := s.svc.Inbox(ctx, principal(ctx), page(req.Params.Limit, req.Params.Cursor))
	if err != nil {
		return nil, err
	}
	return ListTasks200JSONResponse{Items: items, NextCursor: nextCursor(next)}, nil
}

func (s *Server) GetTask(ctx context.Context, req GetTaskRequestObject) (GetTaskResponseObject, error) {
	v, err := s.svc.GetTask(ctx, principal(ctx), req.TaskId)
	if err != nil {
		return nil, err
	}
	return GetTask200JSONResponse(v), nil
}

func (s *Server) DecideTask(ctx context.Context, req DecideTaskRequestObject) (DecideTaskResponseObject, error) {
	v, err := s.svc.Decide(ctx, principal(ctx), req.TaskId, *req.Body)
	if err != nil {
		return nil, err
	}
	return DecideTask200JSONResponse(v), nil
}

func (s *Server) ListDelegations(ctx context.Context, req ListDelegationsRequestObject) (ListDelegationsResponseObject, error) {
	role := ""
	if req.Params.Role != nil {
		role = string(*req.Params.Role)
	}
	items, next, err := s.svc.ListDelegations(ctx, principal(ctx), role, page(req.Params.Limit, req.Params.Cursor))
	if err != nil {
		return nil, err
	}
	return ListDelegations200JSONResponse{Items: items, NextCursor: nextCursor(next)}, nil
}

func (s *Server) CreateDelegation(ctx context.Context, req CreateDelegationRequestObject) (CreateDelegationResponseObject, error) {
	v, err := s.svc.CreateDelegation(ctx, principal(ctx), *req.Body)
	if err != nil {
		return nil, err
	}
	return CreateDelegation201JSONResponse(v), nil
}

func (s *Server) RevokeDelegation(ctx context.Context, req RevokeDelegationRequestObject) (RevokeDelegationResponseObject, error) {
	v, err := s.svc.RevokeDelegation(ctx, principal(ctx), req.DelegationId)
	if err != nil {
		return nil, err
	}
	return RevokeDelegation200JSONResponse(v), nil
}
