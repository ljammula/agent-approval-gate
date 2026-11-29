package mcpapi_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/api/apitest"
	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

// ledgerRig has three interventions an hour apart from apitest.Start (subjects w1..w3, each
// carrying free text), then extra more a second apart from ten hours on.
func ledgerRig(t *testing.T, extra int) *apitest.Rig {
	t.Helper()
	r := apitest.NewRig(t)
	for i := range 3 + extra {
		created := apitest.Start.Add(time.Duration(i) * time.Hour)
		if i >= 3 {
			created = apitest.Start.Add(10*time.Hour + time.Duration(i)*time.Second)
		}
		iv := gate.Intervention{
			ID: uuid.New(), Kind: "reset", Subject: gate.Subject{Kind: "widget", ID: fmt.Sprintf("w%d", i+1)},
			Reason: "CANARY-REASON", Evidence: []string{"CANARY-EVIDENCE"}, Args: map[string]any{"note": "CANARY-ARG"},
			Status: gate.StatusDenied, DecisionNote: "CANARY-NOTE", Outcome: "CANARY-OUTCOME",
			ProposedBy: "a1", ClientKey: fmt.Sprintf("k%d", i), CreatedAt: created, ExpiresAt: created.Add(time.Hour),
		}
		if err := r.Store.Create(t.Context(), iv); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func ledgerArgs(since, until time.Time) map[string]any {
	return map[string]any{"since": since.Format(time.RFC3339), "until": until.Format(time.RFC3339)}
}

// ledgerConfig lets a1 call list_ledger and a2 not.
func ledgerConfig(r *apitest.Rig) mcpapi.Config {
	return mcpapi.Config{Extra: []mcpapi.Tool{mcpapi.ListLedger(r.Gate)}, Allow: map[string][]string{"a1": {mcpapi.ListLedgerName}}}
}

func callLedger(t *testing.T, r *apitest.Rig, args map[string]any) (map[string]any, string) {
	t.Helper()
	return invoke(t, connect(t, serve(t, r, ledgerConfig(r)), apitest.AgentToken), mcpapi.ListLedgerName, args)
}

func ledgerSubjects(out map[string]any) []string {
	ids := []string{}
	for _, e := range out["interventions"].([]any) {
		ids = append(ids, e.(map[string]any)["subject"].(map[string]any)["id"].(string))
	}
	return ids
}

func TestAnAgentWithoutListLedgerCannotSeeOrCallIt(t *testing.T) {
	r := ledgerRig(t, 0)
	url := serve(t, r, ledgerConfig(r))
	a2 := connect(t, url, apitest.Agent2Token)
	if got := toolNames(t, a2); slices.Contains(got, mcpapi.ListLedgerName) {
		t.Errorf("a2 tools = %v, want no list_ledger", got)
	}
	args := ledgerArgs(apitest.Start, apitest.Start.Add(time.Hour))
	if out, errText := invoke(t, a2, mcpapi.ListLedgerName, args); out != nil || errText == "" {
		t.Errorf("a2 list_ledger = %v, %q; want a refusal", out, errText)
	}
	if got := toolNames(t, connect(t, url, apitest.AgentToken)); !slices.Contains(got, mcpapi.ListLedgerName) {
		t.Errorf("a1 tools = %v, want list_ledger", got)
	}
	if got := toolNames(t, connect(t, url, apitest.PersonToken)); len(got) != 0 {
		t.Errorf("person tools = %v, want none", got)
	}
}

func TestListLedgerWindowIsSinceInclusiveUntilExclusive(t *testing.T) {
	r := ledgerRig(t, 0)
	s := apitest.Start
	cases := []struct {
		name         string
		since, until time.Time
		want         []string
	}{
		{"all", s, s.Add(3 * time.Hour), []string{"w3", "w2", "w1"}},
		{"since is inclusive", s.Add(time.Hour), s.Add(3 * time.Hour), []string{"w3", "w2"}},
		{"until is exclusive", s, s.Add(2 * time.Hour), []string{"w2", "w1"}},
		{"a second before until", s, s.Add(2*time.Hour + time.Second), []string{"w3", "w2", "w1"}},
		{"a second after since", s.Add(time.Second), s.Add(3 * time.Hour), []string{"w3", "w2"}},
		{"no data in the window", s.Add(10 * time.Hour), s.Add(11 * time.Hour), []string{}},
	}
	for _, c := range cases {
		out, errText := callLedger(t, r, ledgerArgs(c.since, c.until))
		if errText != "" {
			t.Errorf("%s: %s", c.name, errText)
			continue
		}
		if got := ledgerSubjects(out); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
		if out["full"] != false {
			t.Errorf("%s: full = %v, want false", c.name, out["full"])
		}
	}
}

func TestListLedgerRefusesABadWindowOrArguments(t *testing.T) {
	r := ledgerRig(t, 0)
	s := apitest.Start
	rfc := func(d time.Duration) string { return s.Add(d).Format(time.RFC3339) }
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"no arguments", nil, "since"},
		{"until missing", map[string]any{"since": rfc(0)}, "until"},
		{"since missing", map[string]any{"until": rfc(time.Hour)}, "since"},
		{"until equals since", map[string]any{"since": rfc(0), "until": rfc(0)}, "after since"},
		{"until before since", map[string]any{"since": rfc(time.Hour), "until": rfc(0)}, "after since"},
		{"over 48 hours", map[string]any{"since": rfc(0), "until": rfc(48*time.Hour + time.Second)}, "48 hours"},
		{"not a time", map[string]any{"since": "yesterday", "until": rfc(0)}, "RFC 3339"},
		{"unknown argument", map[string]any{"since": rfc(0), "until": rfc(time.Hour), "limit": 5}, "limit"},
	}
	for _, c := range cases {
		out, errText := callLedger(t, r, c.args)
		if out != nil || !strings.Contains(errText, c.want) {
			t.Errorf("%s: got %v, %q; want a refusal mentioning %q", c.name, out, errText, c.want)
		}
	}
	if out, errText := callLedger(t, r, ledgerArgs(s, s.Add(48*time.Hour))); out == nil {
		t.Errorf("exactly 48 hours: %q, want an answer", errText)
	}
}

func TestListLedgerIsFullWhenTheCapIsHit(t *testing.T) {
	r := ledgerRig(t, gate.MaxList-3) // exactly MaxList rows in the first 24 hours
	s := apitest.Start
	out, errText := callLedger(t, r, ledgerArgs(s, s.Add(24*time.Hour)))
	if errText != "" {
		t.Fatal(errText)
	}
	if n := len(out["interventions"].([]any)); n != gate.MaxList || out["full"] != true {
		t.Errorf("rows = %d, full = %v; want %d and true", n, out["full"], gate.MaxList)
	}
	// A window that leaves one row out is not full.
	out, errText = callLedger(t, r, ledgerArgs(s, s.Add(10*time.Hour+time.Duration(gate.MaxList-1)*time.Second)))
	if errText != "" {
		t.Fatal(errText)
	}
	if out["full"] != false {
		t.Errorf("full = %v with %d rows, want false", out["full"], len(out["interventions"].([]any)))
	}
}

func TestListLedgerShowsCodedFieldsOnly(t *testing.T) {
	r := ledgerRig(t, 0)
	out, errText := callLedger(t, r, ledgerArgs(apitest.Start, apitest.Start.Add(3*time.Hour)))
	if errText != "" {
		t.Fatal(errText)
	}
	entry := out["interventions"].([]any)[0].(map[string]any)
	got := []string{}
	for k := range entry {
		got = append(got, k)
	}
	slices.Sort(got)
	want := []string{"created_at", "decided_at", "expires_at", "id", "kind", "status", "subject"}
	if !slices.Equal(got, want) {
		t.Errorf("entry fields = %v, want %v", got, want)
	}
	if s := fmt.Sprint(out); strings.Contains(s, "CANARY") {
		t.Errorf("free text reached the agent: %s", s)
	}
}

func TestListLedgerReportsTheOldestRowToNarrowUntil(t *testing.T) {
	r := ledgerRig(t, gate.MaxList-3)
	s := apitest.Start
	out, errText := callLedger(t, r, ledgerArgs(s, s.Add(24*time.Hour)))
	if errText != "" {
		t.Fatal(errText)
	}
	if out["full"] != true || out["oldest_created_at"] != s.Format(time.RFC3339) {
		t.Errorf("full = %v, oldest_created_at = %v; want true and %s", out["full"], out["oldest_created_at"], s.Format(time.RFC3339))
	}
	// A window without rows has no oldest row.
	out, _ = callLedger(t, r, ledgerArgs(s.Add(20*time.Hour), s.Add(21*time.Hour)))
	if v, ok := out["oldest_created_at"]; !ok || v != nil {
		t.Errorf("empty window oldest_created_at = %v (present %v), want null", v, ok)
	}
	// The description tells the caller how to continue and that the tool spans agents and subjects.
	tool := mcpapi.ListLedger(r.Gate)
	for _, want := range []string{"oldest_created_at", "every agent", "coded fields only"} {
		if !strings.Contains(tool.Description, want) {
			t.Errorf("description lacks %q", want)
		}
	}
}
