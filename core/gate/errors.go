package gate

import "errors"

// The errors the gate and its stores return.
var (
	ErrInvalid         = errors.New("invalid proposal")
	ErrNoPrincipal     = errors.New("principal has no id")
	ErrNotAgent        = errors.New("only an agent principal with an allow-list may propose")
	ErrNotFound        = errors.New("intervention not found")
	ErrUnknownBefore   = errors.New("unknown before")
	ErrNotPending      = errors.New("intervention is not pending")
	ErrExpired         = errors.New("intervention expired")
	ErrSelfApproval    = errors.New("a proposal cannot be approved by its proposer")
	ErrAgentDecider    = errors.New("an agent cannot approve or reject a proposal")
	ErrNoteRequired    = errors.New("a note is required")
	ErrDuplicateKey    = errors.New("client key already used by this proposer")
	ErrPendingExists   = errors.New("subject already has a pending intervention")
	ErrSubjectNotFound = errors.New("subject not found")
	ErrMoveRefused     = errors.New("the system refused the move")
)

type refusal struct{ why string }

func (r refusal) Error() string        { return r.why }
func (r refusal) Is(target error) bool { return target == ErrMoveRefused }

// Refused is the error an ActionKind returns when the system refuses the move; its text is why.
func Refused(why string) error { return refusal{why: why} }
