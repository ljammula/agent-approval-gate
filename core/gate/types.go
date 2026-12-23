// Package gate lets an agent propose an action on a subject and a person approve or reject it.
// The gate re-checks the subject at approval and runs the action only when it still matches.
package gate

import (
	"time"

	"github.com/google/uuid"
)

// Kind names an action kind.
type Kind string

// Subject is what an action is about.
type Subject struct{ Kind, ID string }

// Observed is a subject's state as its kind reads it.
type Observed map[string]string

// Status is where an intervention stands.
type Status string

// The statuses of an intervention.
const (
	StatusPending  Status = "pending_approval"
	StatusExecuted Status = "executed"
	StatusRefused  Status = "refused"
	StatusRejected Status = "rejected"
	StatusExpired  Status = "expired"
	StatusDenied   Status = "denied"
	StatusFailed   Status = "failed"
)

// Role says what kind of caller a principal is.
type Role string

// The roles of a principal.
const (
	RoleAgent  Role = "agent"
	RolePerson Role = "person"
)

// Principal is who acts. The caller's authentication sets it, never the request body.
type Principal struct {
	ID   string
	Role Role
}

// Proposal is what an agent asks for.
type Proposal struct {
	Kind     Kind
	Subject  Subject
	Reason   string
	Evidence []string
	// Expect is the state the agent saw; it is re-checked at approval.
	Expect map[string]string
	// Args are the kind-specific arguments.
	Args map[string]any
	// ClientKey is the proposer's idempotency key; required.
	ClientKey string
}

// Intervention is a proposal as the gate stores it.
type Intervention struct {
	ID       uuid.UUID
	Kind     Kind
	Subject  Subject
	Reason   string
	Evidence []string
	Expect   map[string]string
	Args     map[string]any
	Status   Status

	ProposedBy   string
	DecidedBy    string
	DecisionNote string
	Outcome      string
	ClientKey    string

	CreatedAt  time.Time
	ExpiresAt  time.Time
	DecidedAt  *time.Time
	ExecutedAt *time.Time

	// ClaimToken is the token of the Claim that won the row; zero until claimed. It is internal:
	// the gate uses it to tell its own claim from another's after a lost reply.
	ClaimToken uuid.UUID

	// RequestHash fingerprints the arguments and expectations as the agent sent them, before the
	// kind's Anchor, so a repeat of the request matches though Anchor changed the arguments. It
	// is internal and never shown; it is empty on a row stored before it existed.
	RequestHash string
}

// Filter selects interventions to list, newest first.
type Filter struct {
	Before     *uuid.UUID // Exclusive list position. Nil starts at the newest row.
	Status     Status     // empty: any
	Kind       Kind       // empty: any
	Subject    *Subject   // nil: any
	ProposedBy string     // empty: any
	Since      time.Time  // zero: any; keeps rows created at or after it
	Until      time.Time  // zero: any; keeps rows created before it
	Limit      int        // outside 1..MaxList: MaxList
}

// Completion is how a claimed intervention ends.
type Completion struct {
	Status  Status
	Outcome string
	At      time.Time      // when it ended; an executed one's ExecutedAt
	Args    map[string]any // an executed one's arguments
}
