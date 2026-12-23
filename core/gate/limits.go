package gate

import "time"

// Limits on what the gate stores and accepts.
const (
	DefaultTTL    = 15 * time.Minute // how long a proposal waits for a decision
	ApprovalGrace = 5 * time.Minute  // how long a claimed approval may stay unrecorded
	// ExecuteTimeout bounds a kind's Current and Execute. It must stay below ApprovalGrace, or
	// ExpireDue could fail a claim whose Execute is still running.
	ExecuteTimeout    = 2 * time.Minute
	MaxList           = 200
	MaxReasonLen      = 500 // runes
	MaxEvidence       = 10  // items
	MaxEvidenceLen    = 300 // runes each
	MaxKindLen        = 64  // bytes
	MaxSubjectKindLen = 32
	MaxSubjectIDLen   = 100
	MaxClientKeyLen   = 200
	MaxNoteLen        = 1000 // runes
	MaxOutcomeLen     = 1000 // runes; a kind's or system's error text is cut to it
	MaxExpectKeys     = 10
	MaxExpectKeyLen   = 64  // runes
	MaxExpectValueLen = 200 // runes
	MaxArgsBytes      = 4096
	MaxArgsKeys       = 20
)

// InterruptedOutcome is the outcome of an approval whose result was never recorded.
const InterruptedOutcome = "approval interrupted before the result was recorded; check the subject"

// LateOutcome is the outcome of an approval whose claim was confirmed too late for the action to
// finish inside ApprovalGrace; nothing ran.
const LateOutcome = "approval confirmed too late to run; nothing ran, check the subject"
