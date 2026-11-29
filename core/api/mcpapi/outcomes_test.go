package mcpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/ljammula/agent-approval-gate/core/api/wire"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ljammula/agent-approval-gate/core/api/apitest"
	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/outcome"
)

// outcomesRig has three outcomes of actions an hour apart (w1 met, w2 missed, w3 pending) and a
// server where a1 may call list_outcomes and a2 may not.
func outcomesRig(t *testing.T) (*apitest.Rig, *httptest.Server) {
	t.Helper()
	r := apitest.NewRig(t)
	r.OpenOutcome(t, "w1", apitest.Start, outcome.StatusMet)
	r.OpenOutcome(t, "w2", apitest.Start.Add(time.Hour), outcome.StatusMissed)
	r.OpenOutcome(t, "w3", apitest.Start.Add(2*time.Hour), outcome.StatusPending)
	cfg := mcpapi.Config{Extra: []mcpapi.Tool{mcpapi.ListOutcomes(r.Outcomes)}, Allow: map[string][]string{"a1": {mcpapi.ListOutcomesName}}}
	return r, serve(t, r, cfg)
}

// listed calls list_outcomes as agent a1 and returns the widget ids it got, newest first.
func listed(t *testing.T, url *httptest.Server, args map[string]any) ([]string, string) {
	t.Helper()
	s := connect(t, url, apitest.AgentToken)
	out, errText := invoke(t, s, mcpapi.ListOutcomesName, args)
	if errText != "" {
		return nil, errText
	}
	ids := []string{}
	for _, o := range out["outcomes"].([]any) {
		ids = append(ids, o.(map[string]any)["subject"].(map[string]any)["id"].(string))
	}
	return ids, ""
}

func TestAnAgentWithoutListOutcomesCannotSeeOrCallIt(t *testing.T) {
	_, url := outcomesRig(t)
	a2 := connect(t, url, apitest.Agent2Token)
	if got := toolNames(t, a2); slices.Contains(got, mcpapi.ListOutcomesName) {
		t.Errorf("a2 tools = %v, want no list_outcomes", got)
	}
	if out, errText := invoke(t, a2, mcpapi.ListOutcomesName, nil); out != nil || errText == "" {
		t.Errorf("a2 list_outcomes = %v, %q; want a refusal", out, errText)
	}
	if got := toolNames(t, connect(t, url, apitest.AgentToken)); !slices.Contains(got, mcpapi.ListOutcomesName) {
		t.Errorf("a1 tools = %v, want list_outcomes", got)
	}
	if got := toolNames(t, connect(t, url, apitest.PersonToken)); len(got) != 0 {
		t.Errorf("person tools = %v, want none", got)
	}
}

func TestListOutcomesIsNewestFirstAndFiltersOnExecutedAt(t *testing.T) {
	_, url := outcomesRig(t)
	cases := []struct {
		name string
		args map[string]any
		want []string
	}{
		{"no filter", nil, []string{"w3", "w2", "w1"}},
		{"status", map[string]any{"status": "missed"}, []string{"w2"}},
		{"subject", map[string]any{"subject_kind": "widget", "subject_id": "w1"}, []string{"w1"}},
		{"kind", map[string]any{"kind": "other"}, []string{}},
		{"since is inclusive of executed_at", map[string]any{"since": apitest.Start.Add(time.Hour).Format(time.RFC3339)}, []string{"w3", "w2"}},
		{"since a second after", map[string]any{"since": apitest.Start.Add(time.Hour + time.Second).Format(time.RFC3339)}, []string{"w3"}},
		{"since after all", map[string]any{"since": apitest.Start.Add(3 * time.Hour).Format(time.RFC3339)}, []string{}},
		{"until is exclusive", map[string]any{"until": apitest.Start.Add(time.Hour).Format(time.RFC3339)}, []string{"w1"}},
		{"until a second after", map[string]any{"until": apitest.Start.Add(time.Hour + time.Second).Format(time.RFC3339)}, []string{"w2", "w1"}},
		{"since and until make a window", map[string]any{"since": apitest.Start.Add(time.Hour).Format(time.RFC3339), "until": apitest.Start.Add(2 * time.Hour).Format(time.RFC3339)}, []string{"w2"}},
		{"limit keeps the newest", map[string]any{"limit": 2}, []string{"w3", "w2"}},
		{"limit with since", map[string]any{"limit": 1, "since": apitest.Start.Add(time.Hour).Format(time.RFC3339)}, []string{"w3"}},
	}
	for _, c := range cases {
		if got, errText := listed(t, url, c.args); errText != "" || !slices.Equal(got, c.want) {
			t.Errorf("%s: list_outcomes(%v) = %v, %q; want %v", c.name, c.args, got, errText, c.want)
		}
	}
}

func TestListOutcomesRefusesBadArguments(t *testing.T) {
	_, url := outcomesRig(t)
	for name, args := range map[string]map[string]any{
		"limit zero":            {"limit": 0},
		"limit over the max":    {"limit": outcome.MaxList + 1},
		"unknown status":        {"status": "bogus"},
		"since not a time":      {"since": "yesterday"},
		"until not a time":      {"until": "yesterday"},
		"until not after since": {"since": apitest.Start.Add(time.Hour).Format(time.RFC3339), "until": apitest.Start.Add(time.Hour).Format(time.RFC3339)},
		"half a subject":        {"subject_kind": "widget"},
		"an unknown argument":   {"agent": "a1"},
	} {
		if got, errText := listed(t, url, args); got != nil || errText == "" {
			t.Errorf("%s: list_outcomes(%v) = %v, %q; want a refusal", name, args, got, errText)
		}
	}
	if _, errText := listed(t, url, map[string]any{"since": "yesterday"}); !strings.Contains(errText, "since is not an RFC 3339 time") {
		t.Errorf("a bad since says %q, want the reason", errText)
	}
}

// The handler guards itself: it does not rely on the schema check that runs before it.
func TestListOutcomesHandlerTreatsEmptyArgumentsAsNoneAndRefusesTheRest(t *testing.T) {
	r, _ := outcomesRig(t)
	tool := mcpapi.ListOutcomes(r.Outcomes)
	for _, raw := range []json.RawMessage{nil, json.RawMessage("null"), json.RawMessage("{}")} {
		out, err := tool.Handle(context.Background(), apitest.Agent, raw)
		if err != nil || len(out.(map[string]any)["outcomes"].([]wire.Outcome)) != 3 {
			t.Errorf("Handle(%q) = %v, %v; want all 3 outcomes", raw, out, err)
		}
	}
	for _, raw := range []string{`{"agent":"a1"}`, `{"status":"bogus"}`, `{"since":"yesterday"}`, `{"subject_id":"w1"}`, `[1]`} {
		if out, err := tool.Handle(context.Background(), apitest.Agent, json.RawMessage(raw)); err == nil || !errors.Is(err, wire.ErrBadRequest) {
			t.Errorf("Handle(%s) = %v, %v; want a bad request", raw, out, err)
		}
	}
}

func TestListOutcomesReturnsCodedFieldsOnly(t *testing.T) {
	_, url := outcomesRig(t)
	out, errText := invoke(t, connect(t, url, apitest.AgentToken), mcpapi.ListOutcomesName, map[string]any{"limit": 1})
	if errText != "" {
		t.Fatal(errText)
	}
	first := out["outcomes"].([]any)[0].(map[string]any)
	got := make([]string, 0, len(first))
	for k := range first {
		got = append(got, k)
	}
	slices.Sort(got)
	want := []string{"deadline", "executed_at", "goal", "intervention_id", "kind", "read_failures", "reason", "settled_at", "status", "subject"}
	if !slices.Equal(got, want) || first["status"] != "pending" {
		t.Errorf("outcome = %v with keys %v, want a pending one with %v", first, got, want)
	}
}
