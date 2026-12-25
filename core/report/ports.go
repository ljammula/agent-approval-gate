package report

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/router"
)

// Clock tells the time.
type Clock interface{ Now() time.Time }

// Tasks is what reports need of the task log; a router.TaskStore is one.
type Tasks interface {
	// Info describes a task: router.ErrTaskNotFound.
	Info(ctx context.Context, id uuid.UUID) (router.TaskInfo, error)
}

// Store keeps the reports.
type Store interface {
	// SaveReport stores r unless its task already has a report; it returns the report the task
	// has (r, or the first one). router.ErrTaskNotFound when a durable store knows no such task.
	SaveReport(ctx context.Context, r Report) (Report, error)
	GetReport(ctx context.Context, id uuid.UUID) (Report, error) // ErrReportNotFound
	// ListReports returns reports newest first; a Limit outside 1..MaxList is MaxList.
	// Before excludes the named report and all newer ones, regardless of the other filters.
	// An unknown id returns gate.ErrUnknownBefore.
	ListReports(ctx context.Context, f Filter) ([]Report, error)
	// AckReport records who acknowledged an unacknowledged report: ErrReportNotFound,
	// ErrAlreadyAcked.
	AckReport(ctx context.Context, id uuid.UUID, by, note string, at time.Time) (Report, error)
}
