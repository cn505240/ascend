package app

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/cn505240/ascend/internal/domain"
)

// Error is a use-case failure with a stable machine-readable code. The HTTP layer turns it into
// an RFC 9457 problem; the agent hands it to the model as a tool error.
type Error struct {
	Code       string
	Status     int
	Detail     string
	Errors     []domain.FieldError
	Unroutable []domain.UnroutableStep
}

func (e *Error) Error() string { return e.Code + ": " + e.Detail }

// Error codes. See SOLUTION.md §7.
const (
	CodeValidation       = "validation_failed"
	CodeUnauthenticated  = "unauthenticated"
	CodeForbidden        = "forbidden"
	CodeNotFound         = "not_found"
	CodeTaskNotOpen      = "task_not_open"
	CodeAlreadyDecided   = "already_decided_in_stage"
	CodeSelfApproval     = "self_approval_forbidden"
	CodeUnroutable       = "unroutable_request"
	CodeInvalidState     = "invalid_state_transition"
	CodeTemplateInactive = "template_inactive"
	CodeConflict         = "conflict"
)

func notFound(what string) *Error {
	return &Error{Code: CodeNotFound, Status: http.StatusNotFound, Detail: what + " not found"}
}

func forbidden(detail string) *Error {
	return &Error{Code: CodeForbidden, Status: http.StatusForbidden, Detail: detail}
}

func invalid(path, code, format string, args ...any) *Error {
	msg := fmt.Sprintf(format, args...)
	return &Error{Code: CodeValidation, Status: http.StatusUnprocessableEntity, Detail: msg,
		Errors: []domain.FieldError{{Path: path, Code: code, Message: msg}}}
}

func conflict(code, format string, args ...any) *Error {
	return &Error{Code: code, Status: http.StatusConflict, Detail: fmt.Sprintf(format, args...)}
}

// fromDomain converts domain errors into app errors and passes anything else through.
func fromDomain(err error) error {
	var ve *domain.ValidationError
	if errors.As(err, &ve) {
		return &Error{Code: CodeValidation, Status: http.StatusUnprocessableEntity,
			Detail: "the input is invalid", Errors: ve.Errors}
	}
	var ue *domain.UnroutableError
	if errors.As(err, &ue) {
		return &Error{Code: CodeUnroutable, Status: http.StatusUnprocessableEntity,
			Detail: ue.Error(), Unroutable: ue.Steps}
	}
	var te *domain.ErrInvalidTransition
	if errors.As(err, &te) {
		return conflict(CodeInvalidState, "%s", te.Error())
	}
	return err
}

// AsError extracts an *Error from err.
func AsError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}
