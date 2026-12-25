// Package report takes one report per task from the agent the task was given to, and an
// acknowledgement of it from a person.
package report

import (
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// Bounds of a report, in runes; evidence uses gate.MaxEvidence items of gate.MaxEvidenceLen.
const (
	MaxTitleLen = 120
	MaxBodyLen  = 8000
	MaxNoteLen  = gate.MaxNoteLen
	// MaxList is the most reports List returns, and the default.
	MaxList = gate.MaxList
)

// Errors of reports. A report's task and caller errors are the router's and the gate's.
var (
	ErrReportNotFound = errors.New("report not found")
	ErrAlreadyAcked   = errors.New("report already acknowledged")
)

// Report is what an agent produced for a task; a person acknowledges it.
type Report struct {
	ID        uuid.UUID
	TaskID    uuid.UUID
	Agent     string
	Subject   gate.Subject
	Title     string
	Body      string
	Evidence  []string
	CreatedAt time.Time
	AckedBy   string
	AckNote   string
	AckedAt   *time.Time
}

// Filter selects reports to list, newest first.
type Filter struct {
	Before *uuid.UUID // exclusive list position; nil starts at the newest report
	Agent  string     // empty: any
	Acked  *bool      // nil: any
	Limit  int        // outside 1..MaxList: MaxList
}
