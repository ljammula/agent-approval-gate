// Package outcome records whether an executed action reached its goal by a deadline.
package outcome

// Pattern: goal setting and monitoring. Sources: Gulli, "Agentic Design Patterns" (Goal Setting
// and Monitoring).
//
// Problem: the gate records that an action ran, not that it worked. Without a goal and a
// deadline written down when the action ran, "did it help" is answered later from memory, and
// an agent that learns from what it did has nothing to learn from.
//
// Flow:
//
//	1. gate     an action kind runs and the intervention is stored as executed
//	2. sweep    Service.Sweep lists the recently executed interventions the outcome store does
//	            not know and asks each kind for its goal (a name and a deadline)
//	3. open     a goal opens a pending outcome; a kind with no goal is recorded as no_goal
//	4. wait     nothing reads the subject before the deadline
//	5. read     at the first sweep at or after the deadline the sweep reads the subject through
//	            the kind's own Current and asks the kind whether the goal was reached
//	6. settle   met or missed is recorded once, stamped with the time that read ended, which
//	            is within Grace of the deadline; a read that starts or ends past Grace, a read that kept failing, a
//	            gone subject, a gone kind or a goal with no usable deadline is recorded as unknown
//
// Switch: Watched. A kind that does not declare a goal is recorded as no_goal and never read;
// declaring one is the only way an action gets an outcome. Service.Lookback and Service.Grace
// bound how old an executed action the sweep still opens and how late a check may be.
//
// Scenario: the dev widget's reset. Resetting widget w1 declares the goal "w1 is off" one minute
// after the reset. A sweep before the minute is over leaves the outcome pending; the first sweep
// at or after it reads the widget and records met or missed. A restart of the service between
// the reset and the deadline loses nothing, because the next sweep opens the outcome and the
// one after the deadline settles it.
//
// Cost: one outcome row per executed action, and one read of the subject per goal, made by the
// sweep and not by the gate. The gate is unchanged: its approval path never waits on a goal.
//
// Not for: judging the decision (that is the person's approval), or a goal that no read of the
// subject can answer. Free text is never stored, only a coded reason.
//
// Eval: TestMissedIsRecordedAtTheDeadlineNotBefore, TestMetIsRecordedAtTheDeadline,
// TestLateCheckIsUnknown, TestReadErrorRetriesUntilGrace, TestSubjectGoneIsUnknown,
// TestUnregisteredKindIsUnknown, TestNoGoalIsRecordedOnce, TestSweepTwiceOpensOne,
// TestSettledAtIsTheReadTimeNotTheDeadline, TestEarlierReadFailureMakesALateCheckReadFailed,
// TestZeroOrPastDeadlineIsBadGoal, TestAPanickingKindDoesNotStopTheSweep,
// TestCancelledSweepSettlesAndRecordsNothing,
// TestTwoSweepersSettleOnce, TestSlowReadOfOneDoesNotLateAnother,
// TestReadThatCrossesTheEndOfGraceIsCheckedLate, TestReadFailedByAnOutcomesOwnTime.
//
// Walk: go test ./examples/... -run TestOutcomeWalk -v

import (
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// Defaults of Service.
const (
	DefaultLookback = time.Hour
	DefaultGrace    = 45 * time.Second // longer than the sweep interval, so a read is never later than this
	// MaxList is the most outcomes List returns, and the default.
	MaxList = gate.MaxList
)

// Errors of outcomes.
var (
	ErrNotFound = errors.New("outcome not found")
	ErrSettled  = errors.New("outcome already settled")
)

// Status is where an outcome stands.
type Status string

// The statuses of an outcome.
const (
	StatusPending Status = "pending"
	StatusMet     Status = "met"
	StatusMissed  Status = "missed"
	StatusUnknown Status = "unknown"
	StatusNoGoal  Status = "no_goal"
)

// Reason says why an outcome is unknown. It is a code, never text.
type Reason string

// The reasons of an unknown outcome.
const (
	ReasonNone        Reason = ""
	ReasonCheckedLate Reason = "checked_late"
	ReasonReadFailed  Reason = "read_failed"
	ReasonSubjectGone Reason = "subject_gone"
	ReasonKindGone    Reason = "kind_gone"
	ReasonBadGoal     Reason = "bad_goal" // the kind gave a zero deadline, or one not after the action
)

// Outcome is whether one executed intervention reached its goal.
type Outcome struct {
	InterventionID uuid.UUID
	Kind           gate.Kind
	Subject        gate.Subject
	Goal           string
	Status         Status
	Reason         Reason
	ExecutedAt     time.Time
	Deadline       *time.Time // nil: no goal
	SettledAt      *time.Time // nil: pending; for met and missed, when the read of the subject ended
	ReadFailures   int        // reads of the subject that failed while pending
}

// Settlement is how a pending outcome ends.
type Settlement struct {
	Status Status
	Reason Reason
	At     time.Time
}

// Filter selects outcomes to list, newest first by when the action ran.
type Filter struct {
	Status  Status        // empty: any
	Kind    gate.Kind     // empty: any
	Subject *gate.Subject // nil: any
	Since   time.Time     // zero: any; keeps outcomes of actions executed at or after it
	Until   time.Time     // zero: any; keeps outcomes of actions executed before it
	Limit   int           // outside 1..MaxList: MaxList
}
