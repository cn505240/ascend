package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cn505240/ascend/internal/agent"
	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/httpapi"
	"github.com/cn505240/ascend/internal/llm"
	"github.com/cn505240/ascend/internal/platform/auth"
	"github.com/cn505240/ascend/internal/seed"
	"github.com/cn505240/ascend/internal/store"
	"github.com/cn505240/ascend/internal/testutil/pgtest"
)

type api struct {
	t      *testing.T
	srv    *httptest.Server
	tokens map[uuid.UUID]string
}

func newAPI(t *testing.T) *api {
	t.Helper()
	return newAPIWithModel(t, nil)
}

// newAPIWithModel serves the agent too when model is non-nil.
func newAPIWithModel(t *testing.T, model llm.Model) *api {
	t.Helper()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	st := store.New(pgtest.New(t))
	require.NoError(t, seed.Directory(t.Context(), st.Q(t.Context())))
	svc := app.New(st)
	require.NoError(t, seed.Templates(t.Context(), svc))
	cfg := httpapi.Config{Service: svc, Tokens: auth.NewTokens("test-secret", time.Hour),
		Ready: func(ctx context.Context) error { return st.Pool().Ping(ctx) }, DevMode: true}
	if model != nil {
		cfg.Agent = agent.New(svc, st, model, agent.Config{}).WithoutBackoff()
	}
	server := httpapi.New(cfg)
	srv := httptest.NewServer(server.Handler())
	t.Cleanup(srv.Close)
	return &api{t: t, srv: srv, tokens: map[uuid.UUID]string{}}
}

func (a *api) token(who uuid.UUID) string {
	if tok, ok := a.tokens[who]; ok {
		return tok
	}
	var out struct{ Token string }
	a.do("", http.MethodPost, "/dev/token", map[string]any{"user_id": who}, http.StatusOK, &out)
	a.tokens[who] = out.Token
	return out.Token
}

// do sends a request as who (uuid.Nil for none), asserts the status, and decodes into out.
func (a *api) do(token, method, path string, body any, wantStatus int, out any) http.Header {
	a.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(a.t, err)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(a.t.Context(), method, a.srv.URL+path, r)
	require.NoError(a.t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(a.t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(a.t, err)
	require.Equalf(a.t, wantStatus, resp.StatusCode, "%s %s: %s", method, path, raw)
	if out != nil {
		require.NoError(a.t, json.Unmarshal(raw, out), string(raw))
	}
	return resp.Header
}

func (a *api) as(who uuid.UUID, method, path string, body any, wantStatus int, out any) http.Header {
	a.t.Helper()
	return a.do(a.token(who), method, path, body, wantStatus, out)
}

type problem struct {
	Type   string `json:"type"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
	Errors []struct {
		Path, Code string
	} `json:"errors"`
}

func (a *api) templateID(key string) string {
	var list struct {
		Items []struct {
			ID  string `json:"id"`
			Key string `json:"key"`
		}
	}
	a.as(seed.Sarah, http.MethodGet, "/workflow-templates", nil, http.StatusOK, &list)
	for _, it := range list.Items {
		if it.Key == key {
			return it.ID
		}
	}
	a.t.Fatalf("no template %s", key)
	return ""
}

func TestPublicEndpointsAndAuthentication(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	a.do("", http.MethodGet, "/healthz", nil, http.StatusOK, nil)
	a.do("", http.MethodGet, "/readyz", nil, http.StatusOK, nil)
	a.do("", http.MethodGet, "/docs", nil, http.StatusOK, nil)

	var p problem
	a.do("", http.MethodGet, "/me", nil, http.StatusUnauthorized, &p)
	assert.Equal(t, "unauthenticated", p.Type)
	a.do("not-a-token", http.MethodGet, "/me", nil, http.StatusUnauthorized, &p)

	var me struct{ Name string }
	h := a.as(seed.Sarah, http.MethodGet, "/me", nil, http.StatusOK, &me)
	assert.Equal(t, "Sarah Chen", me.Name)
	assert.NotEmpty(t, h.Get("X-Trace-Id"))

	a.do("", http.MethodPost, "/dev/token", map[string]any{"user_id": uuid.New()}, http.StatusUnauthorized, &p)
}

func TestSubmitAndApproveOverHTTP(t *testing.T) {
	t.Parallel()
	a := newAPI(t)

	var req struct {
		ID        string
		State     string
		WaitingOn []struct{ Name string } `json:"waiting_on"`
	}
	a.as(seed.Sarah, http.MethodPost, "/requests", map[string]any{
		"template_id": a.templateID("purchase-request"), "title": "Laptop",
		"fields": map[string]any{"amount": 500000, "category": "hardware", "vendor": "Apple", "justification": "Died"},
	}, http.StatusCreated, &req)
	assert.Equal(t, "pending", req.State)
	assert.Len(t, req.WaitingOn, 2)

	var inbox struct {
		Items []struct {
			ID       string
			ActingAs string `json:"acting_as"`
		}
		NextCursor *string `json:"next_cursor"`
	}
	a.as(seed.Bob, http.MethodGet, "/tasks", nil, http.StatusOK, &inbox)
	require.Len(t, inbox.Items, 1)
	assert.Nil(t, inbox.NextCursor)

	var p problem
	a.as(seed.Bob, http.MethodPost, "/tasks/"+inbox.Items[0].ID+"/decision", map[string]any{"outcome": "reject"}, http.StatusUnprocessableEntity, &p)
	assert.Equal(t, "validation_failed", p.Type)
	assert.Equal(t, "comment", p.Errors[0].Path)

	a.as(seed.Bob, http.MethodPost, "/tasks/"+inbox.Items[0].ID+"/decision", map[string]any{"outcome": "approve"}, http.StatusOK, &req)
	assert.Equal(t, "approved", req.State)

	a.as(seed.Bob, http.MethodPost, "/tasks/"+inbox.Items[0].ID+"/decision", map[string]any{"outcome": "approve"}, http.StatusConflict, &p)
	assert.Equal(t, "task_not_open", p.Type)

	var audit struct {
		Items []struct{ Action string }
	}
	a.as(seed.Sarah, http.MethodGet, "/requests/"+req.ID+"/audit", nil, http.StatusOK, &audit)
	assert.Equal(t, "request.completed", audit.Items[len(audit.Items)-1].Action)

	// Frank isn't involved: 404, not 403.
	a.as(seed.Frank, http.MethodGet, "/requests/"+req.ID, nil, http.StatusNotFound, &p)
	assert.Equal(t, "not_found", p.Type)
}

func TestValidationProblems(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	var p problem

	a.as(seed.Sarah, http.MethodPost, "/requests", map[string]any{
		"template_id": a.templateID("purchase-request"), "title": "Laptop", "fields": map[string]any{"amount": 1.5},
	}, http.StatusUnprocessableEntity, &p)
	assert.Equal(t, "validation_failed", p.Type)
	paths := []string{}
	for _, e := range p.Errors {
		paths = append(paths, e.Path)
	}
	assert.Equal(t, []string{"fields.amount", "fields.category", "fields.justification", "fields.vendor"}, paths)

	a.as(seed.Sarah, http.MethodGet, "/requests/not-a-uuid", nil, http.StatusBadRequest, &p)
	a.as(seed.Sarah, http.MethodGet, "/requests?cursor=nope", nil, http.StatusUnprocessableEntity, &p)

	var leoP struct {
		Type       string
		Unroutable []struct{ Step string } `json:"unroutable"`
	}
	a.as(seed.Leo, http.MethodPost, "/requests", map[string]any{
		"template_id": a.templateID("purchase-request"), "title": "Big",
		"fields": map[string]any{"amount": 2000000, "category": "services", "vendor": "X", "justification": "Y"},
	}, http.StatusUnprocessableEntity, &leoP)
	assert.Equal(t, "unroutable_request", leoP.Type)
	assert.Equal(t, "Legal", leoP.Unroutable[0].Step)
}

func TestTemplateAdminPermissions(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	body := seed.TimeOff()
	body.Key = "time-off-2"

	var p problem
	a.as(seed.Sarah, http.MethodPost, "/workflow-templates", body, http.StatusForbidden, &p)
	assert.Equal(t, "forbidden", p.Type)

	var tv struct {
		ID             string
		CurrentVersion int `json:"current_version"`
		Current        struct{ Route []string }
	}
	a.as(seed.Ada, http.MethodPost, "/workflow-templates", body, http.StatusCreated, &tv)
	assert.Equal(t, 1, tv.CurrentVersion)
	assert.Equal(t, []string{"1. Manager approval: Manager (any of Managers)"}, tv.Current.Route)

	a.as(seed.Ada, http.MethodPost, "/workflow-templates/"+tv.ID+"/versions", body.Definition, http.StatusCreated, &tv)
	assert.Equal(t, 2, tv.CurrentVersion)
	a.as(seed.Sarah, http.MethodGet, "/workflow-templates/"+tv.ID+"/versions/1", nil, http.StatusOK, nil)
	var got struct {
		CurrentVersion int `json:"current_version"`
		Versions       []struct{ Version int }
	}
	a.as(seed.Sarah, http.MethodGet, "/workflow-templates/"+tv.ID, nil, http.StatusOK, &got)
	assert.Equal(t, 2, got.CurrentVersion)
	assert.Len(t, got.Versions, 2)
	a.as(seed.Sarah, http.MethodGet, "/workflow-templates/"+uuid.NewString(), nil, http.StatusNotFound, &p)
	a.as(seed.Ada, http.MethodPost, "/workflow-templates/"+tv.ID+"/deactivate", nil, http.StatusOK, nil)

	a.as(seed.Sarah, http.MethodGet, "/requests?scope=all", nil, http.StatusForbidden, &p)
}

func TestPaginationAndDelegations(t *testing.T) {
	t.Parallel()
	a := newAPI(t)

	var page struct {
		Items      []struct{ Key string }
		NextCursor *string `json:"next_cursor"`
	}
	a.as(seed.Sarah, http.MethodGet, "/workflow-templates?limit=2", nil, http.StatusOK, &page)
	require.Len(t, page.Items, 2)
	require.NotNil(t, page.NextCursor)
	a.as(seed.Sarah, http.MethodGet, "/workflow-templates?limit=2&cursor="+*page.NextCursor, nil, http.StatusOK, &page)
	assert.Len(t, page.Items, 1)
	assert.Nil(t, page.NextCursor)

	var d struct {
		ID     string
		Active bool
	}
	a.as(seed.Frank, http.MethodPost, "/delegations", map[string]any{
		"delegate_id": seed.Fiona, "ends_at": time.Now().Add(time.Hour).Format(time.RFC3339),
	}, http.StatusCreated, &d)
	assert.True(t, d.Active)
	a.as(seed.Frank, http.MethodPost, "/delegations/"+d.ID+"/revoke", nil, http.StatusOK, &d)
	assert.False(t, d.Active)
}

func TestRemainingEndpointsOverHTTP(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	var p problem

	var users struct{ Items []struct{ Name string } }
	a.as(seed.Sarah, http.MethodGet, "/users?q=fiona", nil, http.StatusOK, &users)
	require.Len(t, users.Items, 1)
	assert.Equal(t, "Fiona Walsh", users.Items[0].Name)

	var groups struct {
		Items []struct {
			Name    string
			Members []struct{ Name string }
		}
	}
	a.as(seed.Sarah, http.MethodGet, "/groups?q=finance", nil, http.StatusOK, &groups)
	require.Len(t, groups.Items, 1)
	assert.Len(t, groups.Items[0].Members, 3)

	var req struct{ ID, State string }
	a.as(seed.Sarah, http.MethodPost, "/requests", map[string]any{
		"template_id": a.templateID("time-off"), "title": "Holiday",
		"fields": map[string]any{"days": 2, "kind": "vacation", "dates": "1-2 May"},
	}, http.StatusCreated, &req)

	var mine struct {
		Items      []struct{ ID string }
		NextCursor *string `json:"next_cursor"`
	}
	a.as(seed.Sarah, http.MethodGet, "/requests?scope=mine&state=pending", nil, http.StatusOK, &mine)
	require.Len(t, mine.Items, 1)
	a.as(seed.Ada, http.MethodGet, "/requests?scope=all", nil, http.StatusOK, &mine)
	assert.Len(t, mine.Items, 1)
	a.as(seed.Sarah, http.MethodGet, "/requests/"+req.ID, nil, http.StatusOK, nil)

	var inbox struct{ Items []struct{ ID string } }
	a.as(seed.Bob, http.MethodGet, "/tasks", nil, http.StatusOK, &inbox)
	require.Len(t, inbox.Items, 1)
	var task struct {
		ID       string
		ActingAs string `json:"acting_as"`
		Request  struct{ Title string }
	}
	a.as(seed.Bob, http.MethodGet, "/tasks/"+inbox.Items[0].ID, nil, http.StatusOK, &task)
	assert.Equal(t, "self", task.ActingAs)
	assert.Equal(t, "Holiday", task.Request.Title)
	a.as(seed.Frank, http.MethodGet, "/tasks/"+inbox.Items[0].ID, nil, http.StatusNotFound, &p)

	// Only the requester can withdraw; afterwards it can't be decided.
	a.as(seed.Bob, http.MethodPost, "/requests/"+req.ID+"/withdraw", nil, http.StatusForbidden, &p)
	a.as(seed.Sarah, http.MethodPost, "/requests/"+req.ID+"/withdraw", nil, http.StatusOK, &req)
	assert.Equal(t, "withdrawn", req.State)
	a.as(seed.Bob, http.MethodPost, "/tasks/"+inbox.Items[0].ID+"/decision", map[string]any{"outcome": "approve"}, http.StatusConflict, &p)

	var delegations struct {
		Items []struct{ Delegator struct{ Name string } }
	}
	a.as(seed.Frank, http.MethodPost, "/delegations", map[string]any{
		"delegate_id": seed.Fiona, "ends_at": time.Now().Add(time.Hour).Format(time.RFC3339),
	}, http.StatusCreated, nil)
	a.as(seed.Fiona, http.MethodGet, "/delegations?role=delegate", nil, http.StatusOK, &delegations)
	require.Len(t, delegations.Items, 1)
	assert.Equal(t, "Frank Osei", delegations.Items[0].Delegator.Name)
	a.as(seed.Fiona, http.MethodGet, "/delegations?role=boss", nil, http.StatusUnprocessableEntity, &p)

	a.do("", http.MethodGet, "/openapi.yaml", nil, http.StatusOK, nil)
}

func TestMalformedBodiesAreBadRequests(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, a.srv.URL+"/requests", strings.NewReader("{not json"))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+a.token(seed.Sarah))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, "application/problem+json", resp.Header.Get("Content-Type"))
}

func TestDevTokenDisabledOutsideDevMode(t *testing.T) {
	t.Parallel()
	st := store.New(pgtest.New(t))
	require.NoError(t, seed.Directory(t.Context(), st.Q(t.Context())))
	srv := httptest.NewServer(httpapi.New(httpapi.Config{Service: app.New(st), Tokens: auth.NewTokens("s", time.Hour)}).Handler())
	defer srv.Close()
	resp, err := http.Post(srv.URL+"/dev/token", "application/json", strings.NewReader(`{"user_id":"`+seed.Sarah.String()+`"}`))
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}
