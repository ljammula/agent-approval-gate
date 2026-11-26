package router

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Clock tells the time.
type Clock interface{ Now() time.Time }

// Alerts lists the open alerts, in the sequence the source ranks them within one priority.
type Alerts interface {
	Open(ctx context.Context) ([]AlertRef, error)
}

// TaskStore keeps the tasks and makes the claim rules durable and atomic.
type TaskStore interface {
	// ClaimTask records t unless the agent used its budget (OverBudget) or a task for the same
	// kind and subject was claimed since lim.DedupeSince (Duplicate); the budget is checked
	// first. The checks and the insert are one atomic step per agent. ErrInvalid when t.ID is
	// already stored. ErrUnstorableTask (wrapped) when the store refuses the row itself, such
	// as a value a column or index cannot hold; the router skips that candidate, and no other
	// error is skipped.
	ClaimTask(ctx context.Context, t Task, lim ClaimLimits) (ClaimResult, error)
	// Info describes a task: ErrTaskNotFound.
	Info(ctx context.Context, id uuid.UUID) (TaskInfo, error)
	// FinishTask records the outcome of an unfinished task: ErrTaskNotFound, ErrAlreadyFinished.
	FinishTask(ctx context.Context, id uuid.UUID, outcome Outcome, note string, at time.Time) error
}
