package mcpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/ljammula/agent-approval-gate/core/api/wire"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

// ListLedgerName is the name of the opt-in tool that reads the ledger over a window of time. It is
// not a core tool: an agent sees it only when the Allow entry of its principal lists it.
const ListLedgerName = "list_ledger"

// MaxLedgerWindow is the longest window list_ledger answers for.
const MaxLedgerWindow = 48 * time.Hour

type listLedgerIn struct {
	Since string `json:"since"`
	Until string `json:"until"`
}

// ListLedger is the extra tool list_ledger: the interventions created in a window, newest first,
// as the same coded entries list_interventions shows (ids, kind, subject, status, times; no free
// text and no args). Unlike list_interventions it needs no subject, so the window is required and
// bounded: since is inclusive, until exclusive, both RFC 3339, until after since and at most
// MaxLedgerWindow later. The result is {"interventions": [...], "full": bool, "oldest_created_at": time|null}; full is true when
// the gate's list cap (gate.MaxList) was reached, so older rows of the window may be missing.
// oldest_created_at is the creation time of the oldest row returned (null when there is none): when
// full is true, query again with until set to it to read the older rows.
// The tool is cross-agent and cross-subject: it shows every agent's interventions about every
// subject, which is safe only because an entry is coded fields only. It is opt-in per agent.
// The window filters in the store (gate.Filter.Since and Until), before the cap.
func ListLedger(l Ledger) Tool {
	return Tool{
		Name: ListLedgerName,
		Description: "List the interventions created in a time window, newest first, as coded entries. since is inclusive and until " +
			"exclusive (RFC 3339); the window is at most 48 hours. It covers every agent and every subject, with coded fields only. " +
			"full is true when the list was cut at its cap; then query again with until set to oldest_created_at to read the older rows.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"since": map[string]any{"type": "string", "description": "RFC 3339 time; interventions created at or after it"},
				"until": map[string]any{"type": "string", "description": "RFC 3339 time; interventions created before it"},
			},
			"required":             []string{"since", "until"},
			"additionalProperties": false,
		},
		Handle: func(ctx context.Context, _ gate.Principal, raw json.RawMessage) (any, error) {
			var in listLedgerIn
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&in); err != nil {
				return nil, wire.BadRequest("arguments are not the expected object")
			}
			since, until, err := in.window()
			if err != nil {
				return nil, err
			}
			ivs, err := l.List(ctx, gate.Filter{Since: since, Until: until, Limit: gate.MaxList})
			if err != nil {
				return nil, err
			}
			out := map[string]any{"interventions": ledgerEntries(ivs), "full": len(ivs) >= gate.MaxList, "oldest_created_at": nil}
			if len(ivs) > 0 {
				out["oldest_created_at"] = ivs[len(ivs)-1].CreatedAt
			}
			return out, nil
		},
	}
}

func (in listLedgerIn) window() (since, until time.Time, err error) {
	since, err = time.Parse(time.RFC3339, in.Since)
	if err != nil {
		return since, until, wire.BadRequest("since is not an RFC 3339 time")
	}
	until, err = time.Parse(time.RFC3339, in.Until)
	if err != nil {
		return since, until, wire.BadRequest("until is not an RFC 3339 time")
	}
	switch {
	case !until.After(since):
		return since, until, wire.BadRequest("until must be after since")
	case until.Sub(since) > MaxLedgerWindow:
		return since, until, wire.BadRequest("the window is longer than 48 hours")
	}
	return since, until, nil
}
