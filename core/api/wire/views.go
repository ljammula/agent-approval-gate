package wire

import (
	"encoding/json"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/report"
	"github.com/ljammula/agent-approval-gate/core/router"
)

// Subject is the JSON of a gate.Subject.
type Subject struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Principal is the JSON of a gate.Principal.
type Principal struct {
	ID   string `json:"id"`
	Role string `json:"role"`
}

// FromPrincipal converts p to its JSON shape.
func FromPrincipal(p gate.Principal) Principal {
	return Principal{ID: p.ID, Role: string(p.Role)}
}

// Intervention is the JSON of a gate.Intervention.
type Intervention struct {
	ID           string            `json:"id"`
	Kind         string            `json:"kind"`
	Subject      Subject           `json:"subject"`
	Reason       string            `json:"reason"`
	Evidence     []string          `json:"evidence"`
	Expect       map[string]string `json:"expect"`
	Args         map[string]any    `json:"args"`
	Status       string            `json:"status"`
	ProposedBy   string            `json:"proposed_by"`
	DecidedBy    string            `json:"decided_by"`
	DecisionNote string            `json:"decision_note"`
	Outcome      string            `json:"outcome"`
	ClientKey    string            `json:"client_key"`
	CreatedAt    time.Time         `json:"created_at"`
	ExpiresAt    time.Time         `json:"expires_at"`
	DecidedAt    *time.Time        `json:"decided_at"`
	ExecutedAt   *time.Time        `json:"executed_at"`
}

// FromIntervention converts iv to its JSON shape.
func FromIntervention(iv gate.Intervention) Intervention {
	return Intervention{
		ID: iv.ID.String(), Kind: string(iv.Kind), Subject: Subject(iv.Subject), Reason: iv.Reason,
		Evidence: iv.Evidence, Expect: iv.Expect, Args: iv.Args, Status: string(iv.Status),
		ProposedBy: iv.ProposedBy, DecidedBy: iv.DecidedBy, DecisionNote: iv.DecisionNote,
		Outcome: iv.Outcome, ClientKey: iv.ClientKey, CreatedAt: iv.CreatedAt, ExpiresAt: iv.ExpiresAt,
		DecidedAt: iv.DecidedAt, ExecutedAt: iv.ExecutedAt,
	}
}

// Interventions converts a list.
func Interventions(ivs []gate.Intervention) []Intervention {
	out := make([]Intervention, 0, len(ivs))
	for _, iv := range ivs {
		out = append(out, FromIntervention(iv))
	}
	return out
}

// Report is the JSON of a report.Report.
type Report struct {
	ID        string     `json:"id"`
	TaskID    string     `json:"task_id"`
	Agent     string     `json:"agent"`
	Subject   Subject    `json:"subject"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	Evidence  []string   `json:"evidence"`
	CreatedAt time.Time  `json:"created_at"`
	AckedBy   string     `json:"acked_by"`
	AckNote   string     `json:"ack_note"`
	AckedAt   *time.Time `json:"acked_at"`
}

// FromReport converts r to its JSON shape.
func FromReport(r report.Report) Report {
	return Report{
		ID: r.ID.String(), TaskID: r.TaskID.String(), Agent: r.Agent, Subject: Subject(r.Subject),
		Title: r.Title, Body: r.Body, Evidence: r.Evidence, CreatedAt: r.CreatedAt,
		AckedBy: r.AckedBy, AckNote: r.AckNote, AckedAt: r.AckedAt,
	}
}

// Reports converts a list.
func Reports(rs []report.Report) []Report {
	out := make([]Report, 0, len(rs))
	for _, r := range rs {
		out = append(out, FromReport(r))
	}
	return out
}

// Task is the JSON of a router.Task.
type Task struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	Subject   Subject         `json:"subject"`
	Payload   json.RawMessage `json:"payload"`
	Priority  int             `json:"priority"`
	ClaimedAt time.Time       `json:"claimed_at"`
}

// FromTask converts t to its JSON shape; an empty payload is JSON null.
func FromTask(t router.Task) Task {
	payload := t.Payload
	if len(payload) == 0 {
		payload = json.RawMessage("null")
	}
	return Task{
		ID: t.ID.String(), Kind: t.Kind, Subject: Subject(t.Subject), Payload: payload,
		Priority: t.Priority, ClaimedAt: t.ClaimedAt,
	}
}
