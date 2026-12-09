package domain

import "fmt"

// RequestState is the lifecycle state of a request. Everything except pending is terminal.
type RequestState string

const (
	RequestPending          RequestState = "pending"
	RequestApproved         RequestState = "approved"
	RequestRejected         RequestState = "rejected"
	RequestChangesRequested RequestState = "changes_requested"
	RequestWithdrawn        RequestState = "withdrawn"
)

// Outcome is an approver's decision.
type Outcome string

const (
	OutcomeApprove        Outcome = "approve"
	OutcomeReject         Outcome = "reject"
	OutcomeRequestChanges Outcome = "request_changes"
)

// Valid reports whether o is a known outcome.
func (o Outcome) Valid() bool {
	return o == OutcomeApprove || o == OutcomeReject || o == OutcomeRequestChanges
}

// StepState is the state of one step of an active stage.
type StepState string

const (
	StepPending          StepState = "pending"
	StepActive           StepState = "active"
	StepApproved         StepState = "approved"
	StepRejected         StepState = "rejected"
	StepChangesRequested StepState = "changes_requested"
	StepCancelled        StepState = "cancelled"
)

// Tally counts the decisions made on one step.
type Tally struct {
	Required       int
	Approvals      int
	Rejections     int
	ChangeRequests int
}

// Outcome applies the veto rule: any rejection or change request ends the step at once;
// otherwise it is approved once it has enough approvals.
func (t Tally) Outcome() StepState {
	switch {
	case t.ChangeRequests > 0:
		return StepChangesRequested
	case t.Rejections > 0:
		return StepRejected
	case t.Approvals >= t.Required:
		return StepApproved
	}
	return StepActive
}

// ErrInvalidTransition is returned for a lifecycle change the request's state doesn't allow.
type ErrInvalidTransition struct {
	From   RequestState
	Action string
}

func (e *ErrInvalidTransition) Error() string {
	return fmt.Sprintf("can't %s a request that is %s", e.Action, e.From)
}

// CanWithdraw checks a request may be withdrawn.
func CanWithdraw(s RequestState) error {
	if s != RequestPending {
		return &ErrInvalidTransition{From: s, Action: "withdraw"}
	}
	return nil
}

// CanDecide checks a request still accepts decisions.
func CanDecide(s RequestState) error {
	if s != RequestPending {
		return &ErrInvalidTransition{From: s, Action: "decide on"}
	}
	return nil
}

// CanSupersede checks a request may be superseded by a resubmission.
func CanSupersede(s RequestState) error {
	if s != RequestChangesRequested {
		return &ErrInvalidTransition{From: s, Action: "resubmit"}
	}
	return nil
}
