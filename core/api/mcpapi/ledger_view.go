package mcpapi

import (
	"time"

	"github.com/ljammula/agent-approval-gate/core/api/wire"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

// ledgerEntry is what list_interventions shows an agent about an intervention: coded fields only.
// The free text of other runs (reason, evidence, decision note, outcome) stays out, so one run's
// words cannot steer another.
type ledgerEntry struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	Subject   wire.Subject   `json:"subject"`
	Status    string         `json:"status"`
	Args      map[string]any `json:"args"`
	CreatedAt time.Time      `json:"created_at"`
	DecidedAt *time.Time     `json:"decided_at"`
	ExpiresAt time.Time      `json:"expires_at"`
}

func ledgerEntries(ivs []gate.Intervention) []ledgerEntry {
	out := make([]ledgerEntry, 0, len(ivs))
	for _, iv := range ivs {
		out = append(out, ledgerEntry{
			ID: iv.ID.String(), Kind: string(iv.Kind), Subject: wire.Subject(iv.Subject), Status: string(iv.Status),
			Args: iv.Args, CreatedAt: iv.CreatedAt, DecidedAt: iv.DecidedAt, ExpiresAt: iv.ExpiresAt,
		})
	}
	return out
}
