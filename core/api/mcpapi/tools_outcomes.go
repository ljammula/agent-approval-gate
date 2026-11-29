package mcpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/ljammula/agent-approval-gate/core/api/wire"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
)

// ListOutcomesName is the name of the opt-in tool that reads outcomes. It is not a core tool: an
// agent sees it only when the Allow entry of its principal lists it.
const ListOutcomesName = "list_outcomes"

// OutcomeReader is what list_outcomes needs of the outcome store.
type OutcomeReader interface {
	List(ctx context.Context, f outcome.Filter) ([]outcome.Outcome, error)
}

// listOutcomesIn is the input of list_outcomes. Every filter is optional.
type listOutcomesIn struct {
	Status      string `json:"status"`
	Kind        string `json:"kind"`
	SubjectKind string `json:"subject_kind"`
	SubjectID   string `json:"subject_id"`
	Since       string `json:"since"`
	Until       string `json:"until"`
	Limit       int    `json:"limit"`
}

// ListOutcomes is the extra tool list_outcomes: what became of executed actions, newest first by
// when the action executed. Unlike list_interventions it is not limited to one subject, which is
// safe because every field of an outcome is a code, a time or a count. The result is
// {"outcomes": [...]}, each as wire.Outcome.
//
//   - since is an RFC 3339 time; it keeps outcomes of actions executed at or after it (executed_at,
//     not when the outcome settled or the intervention was proposed).
//   - until is an RFC 3339 time; it keeps outcomes of actions executed before it (exclusive), and
//     with since it must be after it.
//   - limit is 1 through outcome.MaxList and is also the default; the newest outcomes are kept.
//   - subject_kind and subject_id go together.
func ListOutcomes(r OutcomeReader) Tool {
	return Tool{
		Name: ListOutcomesName,
		Description: "List outcomes: whether executed actions reached their goal. Newest first by when the action executed; " +
			"since keeps actions executed at or after it; limit defaults to and is at most 200.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"status": map[string]any{
					"type": "string", "enum": []string{
						string(outcome.StatusPending), string(outcome.StatusMet), string(outcome.StatusMissed),
						string(outcome.StatusUnknown), string(outcome.StatusNoGoal),
					},
					"description": "only outcomes with this status",
				},
				"kind":         map[string]any{"type": "string", "description": "only actions of this kind"},
				"subject_kind": map[string]any{"type": "string", "description": "with subject_id: only actions about this subject"},
				"subject_id":   map[string]any{"type": "string", "description": "with subject_kind"},
				"since":        map[string]any{"type": "string", "description": "RFC 3339 time; only actions executed at or after it"},
				"until":        map[string]any{"type": "string", "description": "RFC 3339 time; only actions executed before it"},
				"limit":        map[string]any{"type": "integer", "minimum": 1, "maximum": outcome.MaxList, "description": "at most this many, newest first"},
			},
			"additionalProperties": false,
		},
		Handle: func(ctx context.Context, _ gate.Principal, raw json.RawMessage) (any, error) {
			var in listOutcomesIn
			if len(raw) == 0 || string(raw) == "null" {
				raw = json.RawMessage(`{}`)
			}
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&in); err != nil {
				return nil, wire.BadRequest("arguments are not the expected object")
			}
			f, err := in.filter()
			if err != nil {
				return nil, err
			}
			list, err := r.List(ctx, f)
			if err != nil {
				return nil, err
			}
			return map[string]any{"outcomes": wire.Outcomes(list)}, nil
		},
	}
}

func (in listOutcomesIn) filter() (outcome.Filter, error) {
	f := outcome.Filter{Status: outcome.Status(in.Status), Kind: gate.Kind(in.Kind), Limit: in.Limit}
	if err := wire.OutcomeStatus(f.Status); err != nil {
		return f, err
	}
	if (in.SubjectKind == "") != (in.SubjectID == "") {
		return f, wire.BadRequest("subject_kind and subject_id go together")
	}
	if in.SubjectKind != "" {
		f.Subject = &gate.Subject{Kind: in.SubjectKind, ID: in.SubjectID}
	}
	if in.Since != "" {
		t, err := time.Parse(time.RFC3339, in.Since)
		if err != nil {
			return f, wire.BadRequest("since is not an RFC 3339 time")
		}
		f.Since = t
	}
	if in.Until != "" {
		t, err := time.Parse(time.RFC3339, in.Until)
		if err != nil {
			return f, wire.BadRequest("until is not an RFC 3339 time")
		}
		if !f.Since.IsZero() && !t.After(f.Since) {
			return f, wire.BadRequest("until must be after since")
		}
		f.Until = t
	}
	return f, nil
}
