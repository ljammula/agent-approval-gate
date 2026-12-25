package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/api/apitest"
	"github.com/ljammula/agent-approval-gate/core/api/httpapi"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/report"
	"github.com/ljammula/agent-approval-gate/core/router"
)

// call sends one request through the auth middleware and returns the status and body.
func call(t *testing.T, a auth.Authenticator, d httpapi.Deps, method, path, token, body string) (int, string) {
	t.Helper()
	var rd *strings.Reader
	if body != "" {
		rd = strings.NewReader(body)
	} else {
		rd = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	auth.Require(a)(httpapi.New(d)).ServeHTTP(rec, req)
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

func rigDeps(r *apitest.Rig) httpapi.Deps {
	return httpapi.Deps{Gate: r.Gate, Reports: r.Reports, Outcomes: r.Outcomes}
}

func field(t *testing.T, body, key string) any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return m[key]
}

func TestNoOrWrongTokenIs401OnEveryRoute(t *testing.T) {
	r := apitest.NewRig(t)
	id := uuid.NewString()
	routes := []struct{ method, path string }{
		{"GET", "/v1/interventions"}, {"GET", "/v1/interventions/" + id},
		{"POST", "/v1/interventions/" + id + "/approve"}, {"POST", "/v1/interventions/" + id + "/reject"},
		{"GET", "/v1/reports"}, {"GET", "/v1/reports/" + id}, {"POST", "/v1/reports/" + id + "/ack"},
		{"GET", "/v1/outcomes"}, {"GET", "/v1/interventions/" + id + "/outcome"},
	}
	for _, rt := range routes {
		for _, token := range []string{"", "not-a-known-token-0123456789abcdef012"} {
			if code, body := call(t, r.Tokens, rigDeps(r), rt.method, rt.path, token, `{}`); code != 401 || body != `{"error":"unauthenticated"}` {
				t.Errorf("%s %s token %q = %d %q, want 401", rt.method, rt.path, token, code, body)
			}
		}
	}
	// Without the middleware the routes still refuse: no principal in the context.
	rec := httptest.NewRecorder()
	httpapi.New(rigDeps(r)).ServeHTTP(rec, httptest.NewRequest("GET", "/v1/interventions", nil))
	if rec.Code != 401 {
		t.Errorf("no principal = %d, want 401", rec.Code)
	}
}

func TestAPersonApprovesAndRejectsAnAgentCannot(t *testing.T) {
	r := apitest.NewRig(t)
	d := rigDeps(r)
	iv := r.Propose(t, "k1")
	path := "/v1/interventions/" + iv.ID.String()

	if code, body := call(t, r.Tokens, d, "POST", path+"/approve", apitest.AgentToken, `{"note":"go"}`); code != 403 {
		t.Errorf("proposer approving = %d %s, want 403", code, body)
	}
	if code, _ := call(t, r.Tokens, d, "POST", path+"/approve", apitest.Agent2Token, `{"note":"go"}`); code != 403 {
		t.Errorf("another agent approving = %d, want 403", code)
	}
	if code, _ := call(t, r.Tokens, d, "POST", path+"/reject", apitest.AgentToken, `{"note":"no"}`); code != 403 {
		t.Errorf("agent rejecting = %d, want 403", code)
	}
	code, body := call(t, r.Tokens, d, "POST", path+"/approve", apitest.PersonToken, `{"note":"go"}`)
	if code != 200 || field(t, body, "status") != "executed" || field(t, body, "decided_by") != "p1" || field(t, body, "decision_note") != "go" {
		t.Errorf("person approving = %d %s", code, body)
	}
	if r.Kind.State() != "off" {
		t.Errorf("state after approval = %q, want off", r.Kind.State())
	}
	if code, _ := call(t, r.Tokens, d, "POST", path+"/approve", apitest.Person2Token, `{}`); code != 409 {
		t.Errorf("second approval = %d, want 409", code)
	}

	r2 := apitest.NewRig(t)
	iv2 := r2.Propose(t, "k2")
	code, body = call(t, r2.Tokens, rigDeps(r2), "POST", "/v1/interventions/"+iv2.ID.String()+"/reject", apitest.PersonToken, `{"note":"not now"}`)
	if code != 200 || field(t, body, "status") != "rejected" {
		t.Errorf("person rejecting = %d %s", code, body)
	}
	iv3 := r2.Propose(t, "k3")
	if code, _ := call(t, r2.Tokens, rigDeps(r2), "POST", "/v1/interventions/"+iv3.ID.String()+"/reject", apitest.PersonToken, `{}`); code != 400 {
		t.Errorf("reject without a note = %d, want 400", code)
	}
}

// errStub returns one error from every method.
type errStub struct{ err error }

func (e errStub) Get(context.Context, uuid.UUID) (gate.Intervention, error) {
	return gate.Intervention{}, e.err
}
func (e errStub) List(context.Context, gate.Filter) ([]gate.Intervention, error) { return nil, e.err }
func (e errStub) Approve(context.Context, uuid.UUID, gate.Principal, string) (gate.Intervention, error) {
	return gate.Intervention{}, e.err
}
func (e errStub) Reject(context.Context, uuid.UUID, gate.Principal, string) (gate.Intervention, error) {
	return gate.Intervention{}, e.err
}

func TestEveryErrorMapsToItsStatus(t *testing.T) {
	r := apitest.NewRig(t)
	cases := []struct {
		err    error
		status int
		text   string
	}{
		{auth.ErrUnauthenticated, 401, "unauthenticated"}, {gate.ErrNoPrincipal, 401, "principal has no id"},
		{gate.ErrAgentDecider, 403, "an agent cannot approve or reject a proposal"},
		{gate.ErrSelfApproval, 403, "a proposal cannot be approved by its proposer"},
		{gate.ErrNotAgent, 403, "only an agent principal with an allow-list may propose"},
		{router.ErrNotThisAgent, 403, "the caller is not this agent"},
		{gate.ErrNotFound, 404, "intervention not found"}, {report.ErrReportNotFound, 404, "report not found"},
		{router.ErrTaskNotFound, 404, "task not found"},
		{gate.ErrNotPending, 409, "intervention is not pending"}, {gate.ErrExpired, 409, "intervention expired"},
		{report.ErrAlreadyAcked, 409, "report already acknowledged"},
		{gate.ErrInvalid, 400, "invalid proposal"}, {gate.ErrNoteRequired, 400, "a note is required"},
		{fmt.Errorf("pq: row 7: %w", gate.ErrNotFound), 404, "intervention not found"},
		{fmt.Errorf("%w: note is longer than 1000 characters", gate.ErrInvalid), 400, "invalid proposal: note is longer than 1000 characters"},
	}
	path := "/v1/interventions/" + uuid.NewString()
	for _, c := range cases {
		d := httpapi.Deps{Gate: errStub{c.err}, Reports: r.Reports}
		code, body := call(t, r.Tokens, d, "GET", path, apitest.PersonToken, "")
		if want := `{"error":"` + c.text + `"}`; code != c.status || body != want {
			t.Errorf("%v = %d %s, want %d %s", c.err, code, body, c.status, want)
		}
	}
	code, body := call(t, r.Tokens, httpapi.Deps{Gate: errStub{errors.New("pq: connection refused at 10.0.0.1")}}, "GET", path, apitest.PersonToken, "")
	if code != 500 || body != `{"error":"internal"}` {
		t.Errorf("unknown error = %d %s, want 500 with no internal text", code, body)
	}
	if code, _ := call(t, r.Tokens, rigDeps(r), "GET", "/v1/interventions/not-a-uuid", apitest.PersonToken, ""); code != 400 {
		t.Errorf("bad UUID = %d, want 400", code)
	}
}

func TestBodiesAreBoundedAndMustBeOneKnownObject(t *testing.T) {
	r := apitest.NewRig(t)
	d := rigDeps(r)
	iv := r.Propose(t, "k1")
	path := "/v1/interventions/" + iv.ID.String() + "/approve"
	big := `{"note":"` + strings.Repeat("x", httpapi.MaxBodyBytes) + `"}`
	for name, body := range map[string]string{
		"over 64 KiB":    big,
		"unknown field":  `{"note":"ok","extra":1}`,
		"array":          `["note"]`,
		"string":         `"note"`,
		"null":           `null`,
		"empty":          ``,
		"two objects":    `{"note":"a"}{"note":"b"}`,
		"wrong type":     `{"note":5}`,
		"truncated":      `{"note":`,
		"extra brace":    `{"note":"ok"}}`,
		"extra bracket":  `{"note":"ok"}]`,
		"object then {}": `{"note":"ok"} {}`,
	} {
		if code, resp := call(t, r.Tokens, d, "POST", path, apitest.PersonToken, body); code != 400 {
			t.Errorf("%s = %d %s, want 400", name, code, resp)
		}
	}
	if got, _ := r.Gate.Get(context.Background(), iv.ID); got.Status != gate.StatusPending {
		t.Errorf("a refused body changed the intervention: %s", got.Status)
	}
	exact := `{"note":"` + strings.Repeat("x", httpapi.MaxBodyBytes-len(`{"note":""}`)) + `"}`
	if code, resp := call(t, r.Tokens, d, "POST", path, apitest.PersonToken, exact); code != 400 || !strings.Contains(resp, "invalid") {
		t.Errorf("a body at the cap reaches the gate, whose note limit answers 400 invalid: %d %s", code, resp)
	}
}

// listStub records the filter it was given.
type listStub struct {
	errStub
	got gate.Filter
}

func (l *listStub) List(_ context.Context, f gate.Filter) ([]gate.Intervention, error) {
	l.got = f
	return nil, nil
}

func TestListFiltersAndLimitReachTheGate(t *testing.T) {
	r := apitest.NewRig(t)
	stub := &listStub{}
	d := httpapi.Deps{Gate: stub, Reports: r.Reports}
	path := "/v1/interventions?status=pending_approval&kind=reset&subject_kind=widget&subject_id=w1&proposed_by=a1&limit=5&since=2030-01-01T12:00:00Z"
	code, body := call(t, r.Tokens, d, "GET", path, apitest.PersonToken, "")
	want := gate.Filter{Status: gate.StatusPending, Kind: "reset", Subject: &gate.Subject{Kind: "widget", ID: "w1"}, ProposedBy: "a1", Limit: 5}
	if code != 200 || body != "[]" || stub.got.Status != want.Status || stub.got.Kind != want.Kind || *stub.got.Subject != *want.Subject ||
		stub.got.ProposedBy != "a1" || stub.got.Limit != 5 || stub.got.Since.Format("2006-01-02T15:04:05Z") != "2030-01-01T12:00:00Z" {
		t.Errorf("list = %d %s, filter %+v", code, body, stub.got)
	}
	if stub.got.Before != nil {
		t.Error("unexpected cursor")
	}
	id := uuid.New()
	original := stub.got
	code, body = call(t, r.Tokens, d, "GET", path+"&before="+id.String(), apitest.PersonToken, "")
	original.Before = &id
	if code != 200 || body != "[]" || !reflect.DeepEqual(stub.got, original) {
		t.Errorf("list before = %d %s, filter %+v", code, body, stub.got)
	}
	for _, q := range []string{"limit=x", "status=bogus", "subject_kind=widget", "subject_id=w1", "since=yesterday"} {
		if code, _ := call(t, r.Tokens, d, "GET", "/v1/interventions?"+q, apitest.PersonToken, ""); code != 400 {
			t.Errorf("query %q = %d, want 400", q, code)
		}
	}
}

func TestListAndGetReturnTheStoredIntervention(t *testing.T) {
	r := apitest.NewRig(t)
	d := rigDeps(r)
	iv := r.Propose(t, "k1")
	code, body := call(t, r.Tokens, d, "GET", "/v1/interventions?status=pending_approval&subject_kind=widget&subject_id=w1&limit=5", apitest.PersonToken, "")
	var list []map[string]any
	if err := json.Unmarshal([]byte(body), &list); err != nil || code != 200 || len(list) != 1 || list[0]["id"] != iv.ID.String() {
		t.Errorf("list = %d %s", code, body)
	}
	if code, body := call(t, r.Tokens, d, "GET", "/v1/interventions?status=executed", apitest.PersonToken, ""); code != 200 || body != "[]" {
		t.Errorf("list executed = %d %s, want an empty list", code, body)
	}
	code, body = call(t, r.Tokens, d, "GET", "/v1/interventions/"+iv.ID.String(), apitest.PersonToken, "")
	if code != 200 || field(t, body, "status") != "pending_approval" || field(t, body, "proposed_by") != "a1" || field(t, body, "reason") != "stuck" {
		t.Errorf("get = %d %s", code, body)
	}
	if code, _ := call(t, r.Tokens, d, "GET", "/v1/interventions/"+uuid.NewString(), apitest.PersonToken, ""); code != 404 {
		t.Errorf("get unknown = %d, want 404", code)
	}
}

func TestReportsListGetAckOnce(t *testing.T) {
	r := apitest.NewRig(t)
	d := rigDeps(r)
	task, err := r.Router.Claim(context.Background(), apitest.Agent, "a1")
	if err != nil || task == nil {
		t.Fatalf("Claim = %v, %v", task, err)
	}
	rep, err := r.Reports.Submit(context.Background(), apitest.Agent, task.ID, "Title", "Body", []string{"e"})
	if err != nil {
		t.Fatal(err)
	}
	code, body := call(t, r.Tokens, d, "GET", "/v1/reports?agent=a1&acked=false&limit=5", apitest.PersonToken, "")
	var list []map[string]any
	if err := json.Unmarshal([]byte(body), &list); err != nil || code != 200 || len(list) != 1 || list[0]["id"] != rep.ID.String() {
		t.Errorf("list = %d %s", code, body)
	}
	if code, body := call(t, r.Tokens, d, "GET", "/v1/reports?acked=true", apitest.PersonToken, ""); code != 200 || body != "[]" {
		t.Errorf("list acked = %d %s, want an empty list", code, body)
	}
	if code, _ := call(t, r.Tokens, d, "GET", "/v1/reports?acked=maybe", apitest.PersonToken, ""); code != 400 {
		t.Errorf("bad acked = %d, want 400", code)
	}
	if code, body := call(t, r.Tokens, d, "GET", "/v1/reports/"+rep.ID.String(), apitest.PersonToken, ""); code != 200 || field(t, body, "title") != "Title" {
		t.Errorf("get = %d %s", code, body)
	}
	path := "/v1/reports/" + rep.ID.String() + "/ack"
	if code, _ := call(t, r.Tokens, d, "POST", path, apitest.AgentToken, `{"note":"read"}`); code != 403 {
		t.Errorf("agent ack = %d, want 403", code)
	}
	if code, body := call(t, r.Tokens, d, "POST", path, apitest.PersonToken, `{"note":"read"}`); code != 200 || field(t, body, "acked_by") != "p1" || field(t, body, "ack_note") != "read" {
		t.Errorf("ack = %d %s", code, body)
	}
	if code, _ := call(t, r.Tokens, d, "POST", path, apitest.Person2Token, `{}`); code != 409 {
		t.Errorf("second ack = %d, want 409", code)
	}
	if code, _ := call(t, r.Tokens, d, "GET", "/v1/reports/"+uuid.NewString(), apitest.PersonToken, ""); code != 404 {
		t.Errorf("get unknown = %d, want 404", code)
	}
}

func TestUnknownPathsAndWrongMethodsAnswerJSON(t *testing.T) {
	r := apitest.NewRig(t)
	d := rigDeps(r)
	if code, body := call(t, r.Tokens, d, "GET", "/v1/nothing", apitest.PersonToken, ""); code != 404 || body != `{"error":"not found"}` {
		t.Errorf("unknown path = %d %q, want 404 {\"error\":\"not found\"}", code, body)
	}
	req := httptest.NewRequest("DELETE", "/v1/interventions", nil)
	req.Header.Set("Authorization", "Bearer "+apitest.PersonToken)
	rec := httptest.NewRecorder()
	auth.Require(r.Tokens)(httpapi.New(d)).ServeHTTP(rec, req)
	if rec.Code != 405 || strings.TrimSpace(rec.Body.String()) != `{"error":"method not allowed"}` ||
		rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("wrong method = %d %q type %q allow %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"), rec.Header().Get("Allow"))
	}
}

func TestUnauthorizedIsJSONWithAChallenge(t *testing.T) {
	r := apitest.NewRig(t)
	rec := httptest.NewRecorder()
	auth.Require(r.Tokens)(httpapi.New(rigDeps(r))).ServeHTTP(rec, httptest.NewRequest("GET", "/v1/interventions", nil))
	if rec.Code != 401 || rec.Header().Get("Content-Type") != "application/json" ||
		rec.Header().Get("WWW-Authenticate") != `Bearer realm="aag"` || rec.Body.String() != `{"error":"unauthenticated"}`+"\n" {
		t.Errorf("401 = %d type %q challenge %q body %q", rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("WWW-Authenticate"), rec.Body.String())
	}
}

func TestMeNamesThePrincipalAndNeedsAToken(t *testing.T) {
	r := apitest.NewRig(t)
	d := rigDeps(r)
	for _, c := range []struct{ token, id, role string }{
		{apitest.AgentToken, "a1", "agent"}, {apitest.PersonToken, "p1", "person"},
	} {
		code, body := call(t, r.Tokens, d, "GET", "/v1/me", c.token, "")
		if code != 200 || field(t, body, "id") != c.id || field(t, body, "role") != c.role {
			t.Errorf("GET /v1/me with %s token = %d %q, want %s %s", c.role, code, body, c.id, c.role)
		}
	}
	if code, _ := call(t, r.Tokens, d, "GET", "/v1/me", "", ""); code != 401 {
		t.Errorf("GET /v1/me without a token = %d, want 401", code)
	}
}

func TestInterventionBefore(t *testing.T) {
	r := apitest.NewRig(t)
	iv := r.Propose(t, "k1")
	const path = "/v1/interventions?before="
	for _, tc := range []struct {
		name, id string
		backend  httpapi.Deps
		code     int
		body     string
	}{
		{"empty", "", httpapi.Deps{Gate: errStub{errors.New("unexpected list")}}, 400, `{"error":"bad request: before is not a UUID"}`},
		{"malformed", "invalid", httpapi.Deps{Gate: errStub{errors.New("unexpected list")}}, 400, `{"error":"bad request: before is not a UUID"}`},
		{"missing", uuid.NewString(), rigDeps(r), 400, `{"error":"unknown before"}`},
		{"zero", uuid.Nil.String(), rigDeps(r), 400, `{"error":"unknown before"}`},
		{"last", iv.ID.String(), rigDeps(r), 200, "[]"},
		{"backend", iv.ID.String(), httpapi.Deps{Gate: errStub{errors.New("database down")}}, 500, `{"error":"internal"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := call(t, r.Tokens, tc.backend, "GET", path+tc.id, apitest.PersonToken, "")
			if code != tc.code || body != tc.body {
				t.Errorf("got %d %s, want %d %s", code, body, tc.code, tc.body)
			}
		})
	}
}

func TestInterventionPages(t *testing.T) {
	r := apitest.NewRig(t)
	var want [3 * gate.MaxList]uuid.UUID
	for i := range want {
		iv := r.Propose(t, fmt.Sprintf("k%d", i))
		if _, err := r.Gate.Reject(context.Background(), iv.ID, apitest.Person, "no"); err != nil {
			t.Fatal(err)
		}
		want[len(want)-1-i] = iv.ID
	}
	const path = "/v1/interventions?status=rejected"
	next := path
	for page := range 3 {
		code, body := call(t, r.Tokens, rigDeps(r), "GET", next, apitest.PersonToken, "")
		var rows []struct {
			ID     uuid.UUID
			Status gate.Status
		}
		if err := json.Unmarshal([]byte(body), &rows); err != nil || code != 200 || len(rows) != gate.MaxList {
			t.Fatalf("page %d: status %d, %d rows, error %v", page, code, len(rows), err)
		}
		for i, row := range rows {
			id := want[page*gate.MaxList+i]
			if row.ID != id || row.Status != gate.StatusRejected {
				t.Fatalf("page %d row %d = %v, want rejected %v", page, i, row, id)
			}
		}
		next = path + "&before=" + rows[len(rows)-1].ID.String()
	}
}

// fileReport has agent a1 claim the rig's alert and report on it. It leaves the clock where the
// alert can be claimed again.
func fileReport(t *testing.T, r *apitest.Rig) uuid.UUID {
	t.Helper()
	task, err := r.Router.Claim(context.Background(), apitest.Agent, "a1")
	if err != nil || task == nil {
		t.Fatalf("Claim = %v, %v", task, err)
	}
	rep, err := r.Reports.Submit(context.Background(), apitest.Agent, task.ID, "Title", "Body", []string{"e"})
	if err != nil {
		t.Fatal(err)
	}
	r.Clock.Advance(router.DedupeWindow)
	return rep.ID
}

func TestReportBefore(t *testing.T) {
	r := apitest.NewRig(t)
	id := fileReport(t, r)
	for _, tc := range []struct {
		name, id string
		code     int
		body     string
	}{
		{"empty", "", 400, `{"error":"bad request: before is not a UUID"}`},
		{"malformed", "invalid", 400, `{"error":"bad request: before is not a UUID"}`},
		{"bad escape", "%ZZ", 400, `{"error":"bad request: before is not a UUID"}`},
		{"semicolon", id.String() + ";", 400, `{"error":"bad request: before is not a UUID"}`},
		{"extra character on each side", "x" + id.String() + "y", 400, `{"error":"bad request: before is not a UUID"}`},
		{"bad escape in another parameter", id.String() + "&agent=%ZZ", 200, "[]"},
		{"missing", uuid.NewString(), 400, `{"error":"unknown before"}`},
		{"zero", uuid.Nil.String(), 400, `{"error":"unknown before"}`},
		{"last", id.String(), 200, "[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := call(t, r.Tokens, rigDeps(r), "GET", "/v1/reports?before="+tc.id, apitest.PersonToken, "")
			if code != tc.code || body != tc.body {
				t.Errorf("got %d %s, want %d %s", code, body, tc.code, tc.body)
			}
		})
	}
}

func TestReportPages(t *testing.T) {
	r := apitest.NewRig(t)
	oldest, middle, newest := fileReport(t, r), fileReport(t, r), fileReport(t, r)
	// Only the cursor is acknowledged: newest still matches, so a route that ignores before
	// shows it again.
	const path = "/v1/reports?agent=a1&acked=false&limit=2"
	next := path
	for page, want := range [][]uuid.UUID{{newest, middle}, {oldest}, {}} {
		code, body := call(t, r.Tokens, rigDeps(r), "GET", next, apitest.PersonToken, "")
		var rows []struct{ ID uuid.UUID }
		if err := json.Unmarshal([]byte(body), &rows); err != nil || code != 200 || len(rows) != len(want) {
			t.Fatalf("page %d: status %d, %d rows, error %v; want %d rows", page, code, len(rows), err, len(want))
		}
		for i, row := range rows {
			if row.ID != want[i] {
				t.Fatalf("page %d row %d = %v, want %v", page, i, row.ID, want[i])
			}
		}
		if len(rows) == 0 {
			return
		}
		last := rows[len(rows)-1].ID.String()
		if code, body := call(t, r.Tokens, rigDeps(r), "POST", "/v1/reports/"+last+"/ack", apitest.PersonToken, "{}"); code != 200 {
			t.Fatalf("ack = %d %s", code, body)
		}
		next = path + "&before=" + last
	}
}
