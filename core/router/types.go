// Package router hands open alerts and scheduled periods to the agent that owns their kind. It
// dedupes, keeps each agent within an hourly budget, ranks by priority with aging, and lets kinds
// take turns.
package router

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// Router limits.
const (
	// DedupeWindow: at most one task per (kind, subject) in this time.
	DedupeWindow = 30 * time.Minute
	// BudgetWindow is the span the tasks per hour are counted over.
	BudgetWindow = time.Hour
	// DefaultTasksPerHour is the claims per agent per BudgetWindow when none is configured.
	DefaultTasksPerHour = 60
	// MaxTaskNoteLen bounds the note an agent leaves when it finishes a task, in runes.
	MaxTaskNoteLen = 1000
	// MaxPriority is the highest alert priority; the lowest is 0.
	MaxPriority = 9
	// AgeStep is how long an open alert waits to gain one level of priority.
	AgeStep = 10 * time.Minute
	// MaxPayloadBytes bounds the payload of a task; a larger alert payload becomes JSON null.
	MaxPayloadBytes = 64 * 1024
)

// PeriodSubjectKind is the subject kind of a scheduled task; its ID is the period's start.
const PeriodSubjectKind = "period"

// Outcome is how an agent ended a task.
type Outcome string

// The outcomes a task ends with.
const (
	OutcomeProposed  Outcome = "proposed"
	OutcomeWaited    Outcome = "waited"
	OutcomeEscalated Outcome = "escalated"
	OutcomeReported  Outcome = "reported"
	OutcomeFailed    Outcome = "failed"
)

// Valid says whether o is one of the outcomes above.
func (o Outcome) Valid() bool {
	switch o {
	case OutcomeProposed, OutcomeWaited, OutcomeEscalated, OutcomeReported, OutcomeFailed:
		return true
	}
	return false
}

// Errors the router answers with.
var (
	ErrUnknownAgent    = errors.New("unknown agent")
	ErrBadOutcome      = errors.New("outcome must be proposed, waited, escalated, reported or failed")
	ErrNoteTooLong     = fmt.Errorf("note is longer than %d characters", MaxTaskNoteLen)
	ErrTaskNotFound    = errors.New("task not found")
	ErrAlreadyFinished = errors.New("task already finished")
	// ErrNotThisAgent: the caller is not an agent, or not the agent the call is for.
	ErrNotThisAgent = errors.New("the caller is not this agent")
	// ErrUnstorableTask: the store refused the task row itself (a value its columns or indexes
	// cannot hold). Claim skips the candidate and tries the next one.
	ErrUnstorableTask = errors.New("the store cannot hold this task")
)

// AlertRef is an open alert about one subject, as the alert source lists it.
type AlertRef struct {
	Kind    string
	Subject gate.Subject
	Payload json.RawMessage
	// Priority runs from 0 (lowest) to MaxPriority; a value outside that range is clamped.
	Priority int
	OpenedAt time.Time
}

// Task is one unit of work handed to an agent: an open alert, or a scheduled period.
type Task struct {
	ID        uuid.UUID
	Agent     string
	Kind      string
	Subject   gate.Subject
	Payload   json.RawMessage
	Priority  int
	ClaimedAt time.Time
}

// TaskInfo is what a report needs to know of a task.
type TaskInfo struct {
	Agent    string
	Subject  gate.Subject
	Finished bool
}

// ClaimLimits are what the store applies when it records a claim.
type ClaimLimits struct {
	DedupeSince time.Time // a task for the same kind and subject claimed after this is a duplicate
	BudgetSince time.Time // tasks of the agent claimed after this count against the budget
	Budget      int
}

// ClaimResult is what recording a claim came to.
type ClaimResult int

// The results of ClaimTask.
const (
	Claimed ClaimResult = iota
	Duplicate
	OverBudget
)

// RequireAgent says why by cannot act as an agent: gate.ErrNoPrincipal, or ErrNotThisAgent for a
// person.
func RequireAgent(by gate.Principal) error {
	switch {
	case by.ID == "":
		return gate.ErrNoPrincipal
	case by.Role != gate.RoleAgent:
		return ErrNotThisAgent
	}
	return nil
}
