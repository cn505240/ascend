package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/cn505240/ascend/internal/app"
)

// problem is an RFC 9457 problem document.
type problem struct {
	Type       string `json:"type"`
	Title      string `json:"title"`
	Status     int    `json:"status"`
	Detail     string `json:"detail"`
	Errors     any    `json:"errors,omitempty"`
	Unroutable any    `json:"unroutable,omitempty"`
}

// writeError renders err as a problem. App errors keep their code and status; anything else is
// logged and becomes an opaque 500.
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	if e, ok := app.AsError(err); ok {
		p := problem{Type: e.Code, Title: http.StatusText(e.Status), Status: e.Status, Detail: e.Detail}
		if len(e.Errors) > 0 {
			p.Errors = e.Errors
		}
		if len(e.Unroutable) > 0 {
			p.Unroutable = e.Unroutable
		}
		writeProblem(w, p)
		return
	}
	slog.ErrorContext(r.Context(), "unhandled error", "err", err, "path", r.URL.Path)
	writeProblem(w, problem{Type: "internal", Title: "Internal Server Error", Status: http.StatusInternalServerError,
		Detail: "something went wrong; the error has been logged"})
}

func writeProblem(w http.ResponseWriter, p problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

func badRequest(w http.ResponseWriter, detail string) {
	writeProblem(w, problem{Type: app.CodeValidation, Title: "Bad Request", Status: http.StatusBadRequest, Detail: detail})
}
