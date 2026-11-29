package httpapi_test

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/api/apitest"
	"github.com/ljammula/agent-approval-gate/core/api/httpapi"
	"github.com/ljammula/agent-approval-gate/core/outcome"
)

// outcomeSubjects lists the widget ids of the subjects in a /v1/outcomes body, as served.
func outcomeSubjects(t *testing.T, body string) []string {
	t.Helper()
	var list []struct {
		Subject struct{ ID string } `json:"subject"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	ids := []string{}
	for _, o := range list {
		ids = append(ids, o.Subject.ID)
	}
	return ids
}

// seedOutcomes opens three outcomes of actions that ran an hour apart: w1 met, w2 missed, w3 pending.
func seedOutcomes(t *testing.T, r *apitest.Rig) (met, missed, pending outcome.Outcome) {
	t.Helper()
	met = r.OpenOutcome(t, "w1", apitest.Start, outcome.StatusMet)
	missed = r.OpenOutcome(t, "w2", apitest.Start.Add(time.Hour), outcome.StatusMissed)
	pending = r.OpenOutcome(t, "w3", apitest.Start.Add(2*time.Hour), outcome.StatusPending)
	return met, missed, pending
}

func TestOutcomesListIsNewestFirstAndFiltered(t *testing.T) {
	r := apitest.NewRig(t)
	seedOutcomes(t, r)
	d := rigDeps(r)
	cases := []struct {
		query string
		want  []string
	}{
		{"", []string{"w3", "w2", "w1"}},
		{"?status=missed", []string{"w2"}},
		{"?status=pending&kind=reset", []string{"w3"}},
		{"?kind=other", []string{}},
		{"?subject_kind=widget&subject_id=w1", []string{"w1"}},
		{"?limit=2", []string{"w3", "w2"}},
		// since keeps actions that executed at or after it
		{"?since=" + apitest.Start.Add(time.Hour).Format(time.RFC3339), []string{"w3", "w2"}},
		{"?since=" + apitest.Start.Add(time.Hour+time.Second).Format(time.RFC3339), []string{"w3"}},
		{"?since=" + apitest.Start.Add(3*time.Hour).Format(time.RFC3339), []string{}},
		// until is exclusive
		{"?until=" + apitest.Start.Add(time.Hour).Format(time.RFC3339), []string{"w1"}},
		{"?until=" + apitest.Start.Add(time.Hour+time.Second).Format(time.RFC3339), []string{"w2", "w1"}},
		{"?since=" + apitest.Start.Add(time.Hour).Format(time.RFC3339) + "&until=" + apitest.Start.Add(2*time.Hour).Format(time.RFC3339), []string{"w2"}},
	}
	for _, c := range cases {
		code, body := call(t, r.Tokens, d, "GET", "/v1/outcomes"+c.query, apitest.PersonToken, "")
		if got := outcomeSubjects(t, body); code != 200 || !slices.Equal(got, c.want) {
			t.Errorf("GET /v1/outcomes%s = %d %v, want %v", c.query, code, got, c.want)
		}
	}
	for _, q := range []string{"status=bogus", "limit=x", "since=yesterday", "until=yesterday", "subject_kind=widget", "subject_id=w1"} {
		if code, _ := call(t, r.Tokens, d, "GET", "/v1/outcomes?"+q, apitest.PersonToken, ""); code != 400 {
			t.Errorf("query %q = %d, want 400", q, code)
		}
	}
}

func TestOutcomeOfAnInterventionIsCodedFieldsOnly(t *testing.T) {
	r := apitest.NewRig(t)
	met, _, pending := seedOutcomes(t, r)
	d := rigDeps(r)
	code, body := call(t, r.Tokens, d, "GET", "/v1/interventions/"+met.InterventionID.String()+"/outcome", apitest.PersonToken, "")
	if code != 200 || field(t, body, "status") != "met" || field(t, body, "goal") != "off" || field(t, body, "kind") != "reset" ||
		field(t, body, "intervention_id") != met.InterventionID.String() || field(t, body, "reason") != "" || field(t, body, "settled_at") == nil {
		t.Errorf("get met = %d %s", code, body)
	}
	var keys map[string]any
	if err := json.Unmarshal([]byte(body), &keys); err != nil {
		t.Fatal(err)
	}
	want := []string{"deadline", "executed_at", "goal", "intervention_id", "kind", "read_failures", "reason", "settled_at", "status", "subject"}
	got := make([]string, 0, len(keys))
	for k := range keys {
		got = append(got, k)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("outcome keys = %v, want %v: coded fields only", got, want)
	}
	if code, body := call(t, r.Tokens, d, "GET", "/v1/interventions/"+pending.InterventionID.String()+"/outcome", apitest.PersonToken, ""); code != 200 ||
		field(t, body, "status") != "pending" || field(t, body, "settled_at") != nil || field(t, body, "deadline") == nil {
		t.Errorf("get pending = %d %s", code, body)
	}
}

func TestOutcomeOfAnInterventionWithNoneOrUnknownIs404(t *testing.T) {
	r := apitest.NewRig(t)
	d := rigDeps(r)
	proposed := r.Propose(t, "k1") // not executed, so it has no outcome
	for _, id := range []string{proposed.ID.String(), uuid.NewString()} {
		if code, body := call(t, r.Tokens, d, "GET", "/v1/interventions/"+id+"/outcome", apitest.PersonToken, ""); code != 404 || field(t, body, "error") != "outcome not found" {
			t.Errorf("outcome of %s = %d %s, want 404 outcome not found", id, code, body)
		}
	}
	if code, _ := call(t, r.Tokens, d, "GET", "/v1/interventions/not-a-uuid/outcome", apitest.PersonToken, ""); code != 400 {
		t.Errorf("outcome of a bad id = %d, want 400", code)
	}
}

// Outcomes of every subject reach an agent only through the opt-in MCP tool, so over HTTP a
// person reads them, an agent is refused (403) and a request without a token is 401.
func TestAPersonReadsOutcomesAnAgentIsRefusedAndNoTokenIs401(t *testing.T) {
	r := apitest.NewRig(t)
	met, _, _ := seedOutcomes(t, r)
	d := rigDeps(r)
	one := "/v1/interventions/" + met.InterventionID.String() + "/outcome"
	code, body := call(t, r.Tokens, d, "GET", "/v1/outcomes", apitest.PersonToken, "")
	if got := outcomeSubjects(t, body); code != 200 || len(got) != 3 {
		t.Errorf("person GET /v1/outcomes = %d %v, want 200 and 3 outcomes", code, got)
	}
	if code, _ := call(t, r.Tokens, d, "GET", one, apitest.PersonToken, ""); code != 200 {
		t.Errorf("person GET %s = %d, want 200", one, code)
	}
	for _, path := range []string{"/v1/outcomes", one} {
		for _, token := range []string{apitest.AgentToken, apitest.Agent2Token} {
			if code, body := call(t, r.Tokens, d, "GET", path, token, ""); code != 403 {
				t.Errorf("agent GET %s = %d %s, want 403", path, code, body)
			}
		}
	}
	if code, _ := call(t, r.Tokens, d, "GET", "/v1/outcomes", "", ""); code != 401 {
		t.Errorf("GET /v1/outcomes without a token = %d, want 401", code)
	}
}

func TestOutcomeRoutesAreAbsentWithoutAnOutcomeStore(t *testing.T) {
	r := apitest.NewRig(t)
	d := httpapi.Deps{Gate: r.Gate, Reports: r.Reports}
	if code, _ := call(t, r.Tokens, d, "GET", "/v1/outcomes", apitest.PersonToken, ""); code != 404 {
		t.Errorf("GET /v1/outcomes without a store = %d, want 404", code)
	}
}
