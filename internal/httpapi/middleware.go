package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/cn505240/ascend/internal/app"
)

type ctxKey int

const (
	principalKey ctxKey = iota
	logSlotKey
)

// logSlot lets inner middleware report the authenticated user to the request logger.
type logSlot struct{ userID string }

// principal returns the authenticated caller; the auth middleware guarantees it on protected routes.
func principal(ctx context.Context) app.Principal {
	p, _ := ctx.Value(principalKey).(app.Principal)
	return p
}

// WithPrincipal attaches an authenticated caller to ctx.
func WithPrincipal(ctx context.Context, p app.Principal) context.Context {
	return context.WithValue(ctx, principalKey, p)
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// statusRecorder captures the response status for logging.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// observe assigns request and trace IDs, logs each request, and turns panics into 500s.
func observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		requestID := r.Header.Get("X-Request-Id")
		if requestID == "" {
			requestID = newID()
		}
		traceID := newID() + newID()
		w.Header().Set("X-Request-Id", requestID)
		w.Header().Set("X-Trace-Id", traceID)
		slot := &logSlot{}
		ctx := context.WithValue(app.WithTraceID(r.Context(), traceID), logSlotKey, slot)
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if v := recover(); v != nil {
				slog.ErrorContext(ctx, "panic", "panic", fmt.Sprint(v), "trace_id", traceID)
				writeError(rec, r, fmt.Errorf("panic: %v", v))
			}
			attrs := []any{"method", r.Method, "path", r.URL.Path, "status", rec.status,
				"duration_ms", time.Since(start).Milliseconds(), "request_id", requestID, "trace_id", traceID}
			if slot.userID != "" {
				attrs = append(attrs, "user_id", slot.userID)
			}
			slog.InfoContext(ctx, "http request", attrs...)
		}()
		next.ServeHTTP(rec, r.WithContext(ctx))
	})
}

// publicPaths don't need a bearer token.
var publicPaths = map[string]bool{"/healthz": true, "/readyz": true, "/docs": true, "/openapi.yaml": true, "/dev/token": true}

// authenticate verifies the bearer token and loads the caller.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if publicPaths[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		h := r.Header.Get("Authorization")
		token, ok := strings.CutPrefix(h, "Bearer ")
		if !ok || token == "" {
			writeProblem(w, problem{Type: app.CodeUnauthenticated, Title: "Unauthorized", Status: http.StatusUnauthorized,
				Detail: "send a bearer token in the Authorization header"})
			return
		}
		userID, err := s.tokens.Verify(token)
		if err != nil {
			writeProblem(w, problem{Type: app.CodeUnauthenticated, Title: "Unauthorized", Status: http.StatusUnauthorized,
				Detail: "invalid or expired token"})
			return
		}
		p, err := s.svc.Authenticate(r.Context(), userID)
		if err != nil {
			writeError(w, r, err)
			return
		}
		if slot, ok := r.Context().Value(logSlotKey).(*logSlot); ok {
			slot.userID = p.UserID.String()
		}
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}
