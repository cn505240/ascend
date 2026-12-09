// Package domain is the pure approval engine: field and condition rules, template validation,
// route planning, task allocation and quorum outcomes. It performs no I/O.
package domain

import (
	"fmt"
	"strings"
)

// FieldError is one validation failure, addressed by a JSON-path-like location.
type FieldError struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ValidationError collects every FieldError found, so callers can fix them in one go.
type ValidationError struct {
	Errors []FieldError
}

func (e *ValidationError) Error() string {
	parts := make([]string, len(e.Errors))
	for i, fe := range e.Errors {
		parts[i] = fmt.Sprintf("%s: %s", fe.Path, fe.Message)
	}
	return "validation failed: " + strings.Join(parts, "; ")
}

type errs []FieldError

func (e *errs) add(path, code, format string, args ...any) {
	*e = append(*e, FieldError{Path: path, Code: code, Message: fmt.Sprintf(format, args...)})
}

func (e errs) err() error {
	if len(e) == 0 {
		return nil
	}
	return &ValidationError{Errors: e}
}

func joinPath(base, next string) string {
	if base == "" {
		return next
	}
	if strings.HasPrefix(next, "[") {
		return base + next
	}
	return base + "." + next
}
