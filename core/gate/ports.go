package gate

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Clock tells the time.
type Clock interface{ Now() time.Time }

// ActionKind is one kind of action the gate can propose and carry out.
type ActionKind interface {
	Name() Kind
	// Check says why p is out of bounds, or "". It runs at proposal and again at approval on the
	// stored row, whose Args are JSON-decoded (numbers are float64), so it must accept those.
	Check(p Proposal) string
	// Anchor resolves the proposal against the subject; ErrSubjectNotFound if it is absent, and
	// Refused(why) when the subject's own data rules the proposal out. Both store a denial.
	Anchor(ctx context.Context, p Proposal) (Proposal, error)
	// Current reads the subject's state; ErrSubjectNotFound if it is gone.
	Current(ctx context.Context, p Proposal) (Observed, error)
	// Execute makes the move; Refused(why) when the system refuses it.
	Execute(ctx context.Context, iv Intervention, seen Observed, decider string) error
}

// Store keeps the interventions. Its methods that change a row are conditional, so two callers
// racing for one row cannot both win.
type Store interface {
	// Create stores iv: ErrDuplicateKey when the proposer used iv.ClientKey before,
	// ErrPendingExists when iv is pending and its subject already has a pending one (a row
	// that breaks both gets ErrDuplicateKey), ErrInvalid when iv.ID is already stored.
	Create(ctx context.Context, iv Intervention) error
	ByKey(ctx context.Context, proposedBy, clientKey string) (Intervention, bool, error)
	PendingFor(ctx context.Context, s Subject) (Intervention, bool, error)
	Get(ctx context.Context, id uuid.UUID) (Intervention, error) // ErrNotFound
	// List sorts by creation time, then insertion sequence, both newest first.
	// Before excludes the named row and all newer rows, regardless of filters.
	// An unknown ID returns ErrUnknownBefore.
	List(ctx context.Context, f Filter) ([]Intervention, error)
	// ExpireDue marks every unclaimed pending row whose expiry passed as expired, and every
	// claimed one still pending ApprovalGrace after its claim as failed with InterruptedOutcome.
	ExpireDue(ctx context.Context, now time.Time) error
	// Claim records who decides a pending, unclaimed row: ErrInvalid when by is empty,
	// ErrNotFound, ErrNotPending when the row is claimed or finished, and ErrExpired when
	// !at.Before(ExpiresAt). The winning call stores token in the same write, so a caller whose
	// reply was lost can read the row back and tell its claim from another's.
	Claim(ctx context.Context, id uuid.UUID, by, note string, at time.Time, token uuid.UUID) error
	// Reject records a person's no in one conditional write: status rejected with the decider,
	// note and time, only when the row is pending, unclaimed and not expired at at. ErrNotPending
	// when the row is claimed or finished, ErrExpired when !at.Before(ExpiresAt), ErrNotFound
	// when it does not exist.
	Reject(ctx context.Context, id uuid.UUID, by, note string, at time.Time) (Intervention, error)
	// Complete ends a claimed, still pending row; ErrNotPending otherwise.
	Complete(ctx context.Context, id uuid.UUID, c Completion) (Intervention, error)
}
