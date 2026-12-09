package httpapi

import (
	"context"
	"net/http"

	"github.com/cn505240/ascend/api"
	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/platform/auth"
)

// Server implements the generated StrictServerInterface over the app layer.
type Server struct {
	svc     *app.Service
	tokens  *auth.Tokens
	ready   func(context.Context) error
	devMode bool
	extra   func(*http.ServeMux)
}

// Config wires a Server.
type Config struct {
	Service *app.Service
	Tokens  *auth.Tokens
	// Ready reports whether dependencies (the database) are reachable.
	Ready func(context.Context) error
	// DevMode enables POST /dev/token.
	DevMode bool
	// Mount registers extra routes, e.g. the agent endpoints, behind the same middleware.
	Mount func(*http.ServeMux)
}

// New returns a Server.
func New(cfg Config) *Server {
	return &Server{svc: cfg.Service, tokens: cfg.Tokens, ready: cfg.Ready, devMode: cfg.DevMode, extra: cfg.Mount}
}

var _ StrictServerInterface = (*Server)(nil)

// Handler returns the full HTTP handler: generated routes, docs, and middleware.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	strict := NewStrictHandlerWithOptions(s, nil, StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  func(w http.ResponseWriter, r *http.Request, err error) { badRequest(w, err.Error()) },
		ResponseErrorHandlerFunc: writeError,
	})
	HandlerWithOptions(strict, StdHTTPServerOptions{
		BaseRouter:       mux,
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) { badRequest(w, err.Error()) },
	})
	mux.HandleFunc("GET /openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(api.Spec)
	})
	mux.HandleFunc("GET /docs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(docsPage))
	})
	if s.extra != nil {
		s.extra(mux)
	}
	return observe(s.authenticate(mux))
}

const docsPage = `<!doctype html>
<html>
<head>
  <meta charset="utf-8">
  <title>Ascend API</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5.17.14/swagger-ui.css">
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5.17.14/swagger-ui-bundle.js"></script>
  <script>SwaggerUIBundle({ url: '/openapi.yaml', dom_id: '#swagger-ui', persistAuthorization: true });</script>
</body>
</html>`
