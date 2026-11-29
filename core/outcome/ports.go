package outcome

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// Clock tells the time; a gate.Clock is one.
type Clock = gate.Clock

// Watched is what an action kind also satisfies when it declares a goal for what it did.
type Watched interface {
	// Goal names the goal of an executed intervention and when to check it. ok is false when
	// this intervention has no goal.
	Goal(ctx context.Context, iv gate.Intervention) (name string, deadline time.Time, ok bool, err error)
	// Reached says whether the state the kind's Current read meets the goal. It is a pure
	// predicate.
	Reached(iv gate.Intervention, seen gate.Observed) bool
}

// Gate is what the sweep needs of the gate's store; a gate.Store is one.
type Gate interface {
	Get(ctx context.Context, id uuid.UUID) (gate.Intervention, error)
	List(ctx context.Context, f gate.Filter) ([]gate.Intervention, error)
}

// Store keeps the outcomes.
type Store interface {
	// Open stores o unless its intervention already has an outcome; it returns the stored row
	// (o, or the first one). gate.ErrNotFound when a durable store knows no such intervention.
	Open(ctx context.Context, o Outcome) (Outcome, error)
	// Known says which of ids already have an outcome.
	Known(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error)
	// Due returns up to limit pending outcomes whose deadline is at or before now, earliest first.
	Due(ctx context.Context, now time.Time, limit int) ([]Outcome, error)
	// RecordReadFailure counts one failed read of a pending outcome's subject: ErrNotFound, or
	// ErrSettled when it is no longer pending.
	RecordReadFailure(ctx context.Context, id uuid.UUID) error
	// Settle ends a pending outcome: ErrNotFound, or ErrSettled with the stored row.
	Settle(ctx context.Context, id uuid.UUID, s Settlement) (Outcome, error)
	Get(ctx context.Context, id uuid.UUID) (Outcome, error) // ErrNotFound
	// List returns outcomes newest first; a Limit outside 1..MaxList is MaxList.
	List(ctx context.Context, f Filter) ([]Outcome, error)
}
