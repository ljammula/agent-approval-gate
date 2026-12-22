package a2aapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/api/a2aapi"
	"github.com/ljammula/agent-approval-gate/core/api/a2aapi/a2aapitest"
	"github.com/ljammula/agent-approval-gate/core/api/apitest"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

var widget = gate.Subject{Kind: "widget", ID: "w1"}

// fakeInbox files each message under a subject of its own, or under shared when that is set, and
// remembers who filed what. It is idempotent on (principal, message id).
type fakeInbox struct {
	owner  map[uuid.UUID]string
	filed  map[uuid.UUID]a2aapi.Filed
	byKey  map[string]uuid.UUID
	seen   []a2aapi.Request
	err    error         // returned by File when set
	shared *gate.Subject // every filing uses it: the hazard the Inbox contract rules out
}

func newFakeInbox() *fakeInbox {
	return &fakeInbox{owner: map[uuid.UUID]string{}, filed: map[uuid.UUID]a2aapi.Filed{}, byKey: map[string]uuid.UUID{}}
}

func (f *fakeInbox) File(_ context.Context, by gate.Principal, r a2aapi.Request) (a2aapi.Filed, error) {
	if f.err != nil {
		return a2aapi.Filed{}, f.err
	}
	key := by.ID + "/" + r.MessageID
	if id, ok := f.byKey[key]; ok {
		again := f.filed[id]
		again.Replay = true
		return again, nil
	}
	f.seen = append(f.seen, r)
	id := uuid.New()
	filed := a2aapi.Filed{TaskID: id, Subject: gate.Subject{Kind: "widget", ID: "w-" + id.String()}, At: apitest.Start}
	if f.shared != nil {
		filed.Subject = *f.shared
	}
	f.owner[id], f.filed[id], f.byKey[key] = by.ID, filed, id
	return filed, nil
}

func (f *fakeInbox) Find(_ context.Context, by gate.Principal, id uuid.UUID) (a2aapi.Filed, error) {
	if owner, ok := f.owner[id]; !ok || owner != by.ID {
		return a2aapi.Filed{}, a2aapi.ErrTaskNotFound
	}
	return f.filed[id], nil
}

func TestFakeInboxMeetsTheInboxContract(t *testing.T) {
	a2aapitest.RunInboxContract(t, func(*testing.T) a2aapi.Inbox { return newFakeInbox() },
		func(_ gate.Principal, id string) a2aapi.Request {
			return a2aapi.Request{MessageID: id, Data: map[string]any{"claim_code": "late", "amount_cents": 500}}
		})
}

// fakeLedger returns fixed rows and keeps the filter it was asked with.
type fakeLedger struct {
	rows []gate.Intervention
	got  gate.Filter
}

func (l *fakeLedger) List(_ context.Context, f gate.Filter) ([]gate.Intervention, error) {
	l.got = f
	return l.rows, nil
}

var card = a2aapi.Card{
	Name: "Intake", Description: "files requests", Version: "0.1", URL: "http://example.test/a2a",
	Skills: []a2aapi.Skill{{ID: "file", Name: "File", Description: "files a request", Tags: []string{"intake"}}},
}

type rig struct {
	*apitest.Rig
	inbox *fakeInbox
	srv   *httptest.Server
}

// start serves the inbox over the rig's ledger (nil: the rig's gate) and tokens.
func start(t *testing.T, ledger a2aapi.Ledger) *rig {
	t.Helper()
	r := &rig{Rig: apitest.NewRig(t), inbox: newFakeInbox()}
	r.inbox.shared = &widget // the rig's gate proposes on widget w1
	if ledger == nil {
		ledger = r.Gate
	}
	s, err := a2aapi.New(a2aapi.Deps{Inbox: r.inbox, Ledger: ledger, Card: card})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/a2a", auth.Require(r.Tokens)(auth.AllowRoles(auth.RoleOutside)(s.RPCHandler())))
	mux.Handle("GET /.well-known/agent-card.json", s.CardHandler())
	r.srv = httptest.NewServer(mux)
	t.Cleanup(r.srv.Close)
	return r
}

type reply struct {
	Status int
	Raw    string
	ID     json.RawMessage
	Result json.RawMessage
	Error  *struct {
		Code    int
		Message string
	}
}

// call posts a request as token with the given version header ("": none) and decodes the reply.
func (r *rig) call(t *testing.T, token, version, body string) reply {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, r.srv.URL+"/a2a", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if version != "" {
		req.Header.Set("A2A-Version", version)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := reply{Status: resp.StatusCode, Raw: string(raw)}
	_ = json.Unmarshal(raw, &out)
	return out
}

func rpc(method string, params any) string {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": method, "params": params})
	return string(b)
}

func message(parts ...any) map[string]any {
	return map[string]any{"messageId": "m1", "role": "ROLE_USER", "parts": parts}
}

func send(m map[string]any) string { return rpc("SendMessage", map[string]any{"message": m}) }

var data = map[string]any{"data": map[string]any{"claim_code": "late", "amount_cents": 500}}

func (r *rig) sendOK(t *testing.T) uuid.UUID {
	t.Helper()
	got := r.call(t, apitest.OutsideToken, "1.0", send(message(data)))
	var res struct{ Task a2aapi.Task }
	if got.Error != nil || json.Unmarshal(got.Result, &res) != nil {
		t.Fatalf("SendMessage: %+v", got)
	}
	return uuid.MustParse(res.Task.ID)
}

func (r *rig) getTask(t *testing.T, token string, id string) reply {
	t.Helper()
	return r.call(t, token, "1.0", rpc("GetTask", map[string]any{"id": id}))
}

func (r *rig) task(t *testing.T, id uuid.UUID) a2aapi.Task {
	t.Helper()
	got := r.getTask(t, apitest.OutsideToken, id.String())
	var task a2aapi.Task
	if got.Error != nil || json.Unmarshal(got.Result, &task) != nil {
		t.Fatalf("GetTask: %+v", got)
	}
	return task
}

func TestSendMessageFilesAndReturnsSubmitted(t *testing.T) {
	r := start(t, nil)
	text := map[string]any{"text": "please look"}
	got := r.call(t, apitest.OutsideToken, "1.0", send(message(data, text)))
	var res struct{ Task a2aapi.Task }
	if got.Error != nil || json.Unmarshal(got.Result, &res) != nil {
		t.Fatalf("reply %+v", got)
	}
	if res.Task.Status.State != a2aapi.StateSubmitted || res.Task.ID == "" || string(got.ID) != "7" {
		t.Errorf("task %+v, id %s", res.Task, got.ID)
	}
	want := a2aapi.Request{MessageID: "m1", Text: "please look", Data: map[string]any{"claim_code": "late", "amount_cents": float64(500)}}
	if len(r.inbox.seen) != 1 || fmt.Sprint(r.inbox.seen[0]) != fmt.Sprint(want) {
		t.Errorf("inbox saw %+v, want %+v", r.inbox.seen, want)
	}
}

func TestSendMessageRefusesWhatIsNotOneDataPartAndShortText(t *testing.T) {
	tooLong := map[string]any{"text": strings.Repeat("é", a2aapi.MaxTextRunes+1)}
	exact := map[string]any{"text": strings.Repeat("é", a2aapi.MaxTextRunes)}
	withTask := message(data)
	withTask["taskId"] = uuid.NewString()
	withRef := message(data)
	withRef["referenceTaskIds"] = []string{uuid.NewString()}
	badRole := message(data)
	badRole["role"] = "ROLE_AGENT"
	noID := message(data)
	delete(noID, "messageId")
	cases := []struct {
		name string
		body string
		code int
	}{
		{"no parts", send(message()), -32602},
		{"text only", send(message(map[string]any{"text": "hi"})), -32602},
		{"two data parts", send(message(data, data)), -32602},
		{"two text parts", send(message(data, map[string]any{"text": "a"}, map[string]any{"text": "b"})), -32602},
		{"text over 4000 runes", send(message(data, tooLong)), -32602},
		{"data is an array", send(message(map[string]any{"data": []int{1}})), -32602},
		{"data is null", send(message(map[string]any{"data": nil})), -32602},
		{"text and data in one part", send(message(map[string]any{"text": "a", "data": map[string]any{}})), -32602},
		{"empty part", send(message(data, map[string]any{})), -32602},
		{"url part", send(message(data, map[string]any{"url": "http://x.test/f"})), -32005},
		{"raw part", send(message(data, map[string]any{"raw": "AAAA"})), -32005},
		{"task id: no follow-ups", send(withTask), -32004},
		{"reference ids: no follow-ups", send(withRef), -32004},
		{"agent role", send(badRole), -32602},
		{"no message id", send(noID), -32602},
		{"no message", rpc("SendMessage", map[string]any{}), -32602},
	}
	for _, c := range cases {
		r := start(t, nil)
		got := r.call(t, apitest.OutsideToken, "1.0", c.body)
		if got.Error == nil || got.Error.Code != c.code || len(r.inbox.seen) != 0 {
			t.Errorf("%s: reply %s, filed %d, want code %d", c.name, got.Raw, len(r.inbox.seen), c.code)
		}
	}
	r := start(t, nil)
	if got := r.call(t, apitest.OutsideToken, "1.0", send(message(data, exact))); got.Error != nil {
		t.Errorf("text of exactly %d runes: %s", a2aapi.MaxTextRunes, got.Raw)
	}
}

func TestInboxErrorsReachTheClientAsFixedMessagesOrAClientError(t *testing.T) {
	r := start(t, nil)
	for _, c := range []struct {
		name string
		err  error
		code int
		text string
	}{
		{"client error", &a2aapi.ClientError{Msg: "amount_cents is over the limit"}, -32602, "amount_cents is over the limit"},
		{"client error, wrapped with internal text", fmt.Errorf("pq host 10.0.0.9: %w", &a2aapi.ClientError{Msg: "claim_code is not known"}), -32602, "claim_code is not known"},
		{"busy", a2aapi.ErrBusy, -32000, "too many open requests"},
		{"busy, wrapped with internal text", fmt.Errorf("%w: queue q7 on 10.0.0.9", a2aapi.ErrBusy), -32000, "too many open requests"},
		{"not found", a2aapi.ErrTaskNotFound, -32001, "task not found"},
		{"plain error", errors.New("pq: connection to 10.0.0.9 refused"), -32603, "internal error"},
		{"wrapped plain error", fmt.Errorf("file: %w", errors.New("pq: password for user aag")), -32603, "internal error"},
	} {
		r.inbox.err = c.err
		got := r.call(t, apitest.OutsideToken, "1.0", send(message(data)))
		if got.Error == nil || got.Error.Code != c.code || got.Error.Message != c.text || strings.Contains(got.Raw, "10.0.0.9") || strings.Contains(got.Raw, "password") {
			t.Errorf("%s: reply %s, want %d %q", c.name, got.Raw, c.code, c.text)
		}
	}
}

func TestVersionHeaderIsRequired(t *testing.T) {
	r := start(t, nil)
	for _, v := range []string{"", "0.3", "2.0", "1.0.1"} {
		got := r.call(t, apitest.OutsideToken, v, send(message(data)))
		if got.Error == nil || got.Error.Code != -32009 || len(r.inbox.seen) != 0 {
			t.Errorf("A2A-Version %q: reply %s", v, got.Raw)
		}
	}
}

func intervention(status gate.Status) gate.Intervention {
	decided := apitest.Start.Add(time.Minute)
	return gate.Intervention{
		ID: uuid.New(), Kind: "reset", Subject: widget, Status: status, CreatedAt: apitest.Start,
		Reason: "SECRET-REASON", Evidence: []string{"SECRET-EVIDENCE"}, DecisionNote: "SECRET-NOTE",
		DecidedBy: "SECRET-DECIDER", Outcome: "SECRET-OUTCOME", DecidedAt: &decided,
	}
}

func TestGetTaskDerivesTheStateFromTheLedger(t *testing.T) {
	cases := []struct {
		name     string
		rows     []gate.Intervention
		state    a2aapi.TaskState
		status   string // the status message's data, as JSON; "": no message
		artifact string // the artifact's data; "": none
	}{
		{"no row", nil, a2aapi.StateWorking, "", ""},
		{"pending", []gate.Intervention{intervention(gate.StatusPending)}, a2aapi.StateWorking, `{"waiting_on":"approval"}`, ""},
		{"executed", []gate.Intervention{intervention(gate.StatusExecuted)}, a2aapi.StateCompleted, "", `{"action":"reset","result":"executed"}`},
		{"rejected", []gate.Intervention{intervention(gate.StatusRejected)}, a2aapi.StateRejected, "", ""},
		{"refused", []gate.Intervention{intervention(gate.StatusRefused)}, a2aapi.StateFailed, `{"result":"refused"}`, ""},
		{"failed", []gate.Intervention{intervention(gate.StatusFailed)}, a2aapi.StateFailed, `{"result":"failed"}`, ""},
		{"expired", []gate.Intervention{intervention(gate.StatusExpired)}, a2aapi.StateFailed, `{"result":"expired"}`, ""},
		{"denied", []gate.Intervention{intervention(gate.StatusDenied)}, a2aapi.StateFailed, `{"result":"denied"}`, ""},
		{"newest row wins", []gate.Intervention{intervention(gate.StatusExecuted), intervention(gate.StatusRejected)}, a2aapi.StateCompleted, "", `{"action":"reset","result":"executed"}`},
	}
	for _, c := range cases {
		ledger := &fakeLedger{rows: c.rows}
		r := start(t, ledger)
		id := r.sendOK(t)
		got := r.getTask(t, apitest.OutsideToken, id.String())
		var task a2aapi.Task
		if got.Error != nil || json.Unmarshal(got.Result, &task) != nil {
			t.Fatalf("%s: %+v", c.name, got)
		}
		if task.Status.State != c.state || task.ID != id.String() || task.ContextID != id.String() {
			t.Errorf("%s: task %+v, want state %s", c.name, task, c.state)
		}
		if (c.status == "") != (task.Status.Message == nil) || (c.status != "" && string(task.Status.Message.Parts[0].Data) != c.status) {
			t.Errorf("%s: status message %+v, want data %s", c.name, task.Status.Message, c.status)
		}
		if (c.artifact == "") != (len(task.Artifacts) == 0) || (c.artifact != "" && string(task.Artifacts[0].Parts[0].Data) != c.artifact) {
			t.Errorf("%s: artifacts %+v, want data %s", c.name, task.Artifacts, c.artifact)
		}
		if strings.Contains(got.Raw, "SECRET") {
			t.Errorf("%s: the reply leaks ledger text: %s", c.name, got.Raw)
		}
		if ledger.got.Subject == nil || *ledger.got.Subject != widget || !ledger.got.Since.Equal(apitest.Start) {
			t.Errorf("%s: ledger asked %+v, want the filed subject since the filing", c.name, ledger.got)
		}
	}
}

func TestGetTaskFollowsTheGateFromPendingToCompleted(t *testing.T) {
	r := start(t, nil)
	id := r.sendOK(t)
	if task := r.task(t, id); task.Status.State != a2aapi.StateWorking || task.Status.Message != nil {
		t.Errorf("before a proposal: %+v", task.Status)
	}
	iv := r.Propose(t, "k1")
	if task := r.task(t, id); task.Status.State != a2aapi.StateWorking || task.Status.Message == nil ||
		string(task.Status.Message.Parts[0].Data) != `{"waiting_on":"approval"}` {
		t.Errorf("pending: %+v", task.Status)
	}
	if _, err := r.Gate.Approve(context.Background(), iv.ID, apitest.Person, "ok"); err != nil {
		t.Fatal(err)
	}
	task := r.task(t, id)
	if task.Status.State != a2aapi.StateCompleted || len(task.Artifacts) != 1 || string(task.Artifacts[0].Parts[0].Data) != `{"action":"reset","result":"executed"}` {
		t.Errorf("approved: %+v", task)
	}
}

func TestGetTaskEndsRejectedWhenAPersonRejects(t *testing.T) {
	r := start(t, nil)
	id := r.sendOK(t)
	iv := r.Propose(t, "k1")
	if _, err := r.Gate.Reject(context.Background(), iv.ID, apitest.Person, "no"); err != nil {
		t.Fatal(err)
	}
	if task := r.task(t, id); task.Status.State != a2aapi.StateRejected || len(task.Artifacts) != 0 {
		t.Errorf("rejected: %+v", task)
	}
}

func TestGetTaskIgnoresRowsFromBeforeTheFiling(t *testing.T) {
	r := start(t, nil)
	r.Propose(t, "old")
	r.Clock.Advance(time.Hour)
	// The filing happens later than the proposal; the fake inbox stamps Start, so move it.
	id := r.sendOK(t)
	f := r.inbox.filed[id]
	f.At = apitest.Start.Add(time.Hour)
	r.inbox.filed[id] = f
	if task := r.task(t, id); task.Status.Message != nil {
		t.Errorf("a row from before the filing changed the task: %+v", task.Status)
	}
}

func TestAnotherPrincipalsTaskLooksUnknown(t *testing.T) {
	r := start(t, nil)
	id := r.sendOK(t)
	foreign := r.getTask(t, apitest.Outside2Token, id.String())
	unknown := r.getTask(t, apitest.Outside2Token, uuid.NewString())
	malformed := r.getTask(t, apitest.Outside2Token, "not-a-uuid")
	for name, got := range map[string]reply{"foreign": foreign, "unknown": unknown, "malformed": malformed} {
		if got.Error == nil || got.Error.Code != -32001 || got.Raw != foreign.Raw {
			t.Errorf("%s: %s, want the body %s", name, got.Raw, foreign.Raw)
		}
	}
	if strings.Contains(foreign.Raw, id.String()) {
		t.Errorf("the not-found body names the id: %s", foreign.Raw)
	}
}

func TestOnlyTheOutsideRoleIsAdmitted(t *testing.T) {
	r := start(t, nil)
	for token, want := range map[string]int{apitest.AgentToken: 403, apitest.PersonToken: 403, "": 401, "bogus": 401} {
		got := r.call(t, token, "1.0", send(message(data)))
		if got.Status != want || len(r.inbox.seen) != 0 {
			t.Errorf("token %.8q: status %d, filed %d, want %d", token, got.Status, len(r.inbox.seen), want)
		}
	}
	for token, want := range map[string]int{apitest.OutsideToken: 405, apitest.AgentToken: 403, "": 401} {
		if got := verb(t, http.MethodGet, r.srv.URL+"/a2a", token); got != want {
			t.Errorf("GET /a2a with %.8q = %d, want %d (the role is checked before the method)", token, got, want)
		}
	}
}

func verb(t *testing.T, method, url, token string) int {
	t.Helper()
	req, _ := http.NewRequest(method, url, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestBatchAndOversizedBodiesAreRefused(t *testing.T) {
	r := start(t, nil)
	batch := "[" + send(message(data)) + "," + send(message(data)) + "]"
	if got := r.call(t, apitest.OutsideToken, "1.0", batch); got.Error == nil || got.Error.Code != -32600 || len(r.inbox.seen) != 0 {
		t.Errorf("batch: %s, filed %d", got.Raw, len(r.inbox.seen))
	}
	big := send(message(data, map[string]any{"text": strings.Repeat("a", a2aapi.MaxBodyBytes)}))
	if got := r.call(t, apitest.OutsideToken, "1.0", big); got.Status != http.StatusRequestEntityTooLarge || len(r.inbox.seen) != 0 {
		t.Errorf("oversized body: status %d, filed %d", got.Status, len(r.inbox.seen))
	}
}

func TestMalformedEnvelopesAreRefused(t *testing.T) {
	r := start(t, nil)
	for name, body := range map[string]string{
		"not JSON":       `{`,
		"wrong version":  `{"jsonrpc":"1.0","id":1,"method":"GetTask"}`,
		"no method":      `{"jsonrpc":"2.0","id":1}`,
		"notification":   `{"jsonrpc":"2.0","method":"GetTask","params":{"id":"x"}}`,
		"object id":      `{"jsonrpc":"2.0","id":{},"method":"GetTask"}`,
		"unknown method": `{"jsonrpc":"2.0","id":1,"method":"Nope"}`,
	} {
		if got := r.call(t, apitest.OutsideToken, "1.0", body); got.Error == nil || got.Error.Code > -32600 {
			t.Errorf("%s: %s", name, got.Raw)
		}
	}
}

func TestOtherMethodsAreUnsupported(t *testing.T) {
	r := start(t, nil)
	for method, code := range map[string]int{
		"CancelTask": -32004, "ListTasks": -32004, "SendStreamingMessage": -32004, "SubscribeToTask": -32004,
		"GetExtendedAgentCard": -32004, "CreateTaskPushNotificationConfig": -32003, "GetTaskPushNotificationConfig": -32003,
		"ListTaskPushNotificationConfigs": -32003, "DeleteTaskPushNotificationConfig": -32003,
	} {
		got := r.call(t, apitest.OutsideToken, "1.0", rpc(method, map[string]any{"id": uuid.NewString()}))
		if got.Error == nil || got.Error.Code != code {
			t.Errorf("%s: %s, want %d", method, got.Raw, code)
		}
	}
}

func TestCardIsPublicAndSaysNoStreamingNoPush(t *testing.T) {
	r := start(t, nil)
	resp, err := http.Get(r.srv.URL + "/.well-known/agent-card.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var c map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&c); err != nil || resp.StatusCode != 200 {
		t.Fatalf("card: %d %v", resp.StatusCode, err)
	}
	for _, k := range []string{"name", "description", "supportedInterfaces", "version", "capabilities", "defaultInputModes", "defaultOutputModes", "skills"} {
		if _, ok := c[k]; !ok {
			t.Errorf("card has no %q", k)
		}
	}
	caps, _ := json.Marshal(c["capabilities"])
	iface, _ := json.Marshal(c["supportedInterfaces"])
	if string(caps) != `{"pushNotifications":false,"streaming":false}` ||
		string(iface) != `[{"protocolBinding":"JSONRPC","protocolVersion":"1.0","url":"http://example.test/a2a"}]` {
		t.Errorf("capabilities %s, interfaces %s", caps, iface)
	}
}

func TestNewRefusesAnIncompleteSetup(t *testing.T) {
	in, led := newFakeInbox(), &fakeLedger{}
	bad := card
	bad.URL = ""
	badSkill := card
	badSkill.Skills = []a2aapi.Skill{{ID: "x"}}
	for name, d := range map[string]a2aapi.Deps{
		"no inbox": {Ledger: led, Card: card}, "no ledger": {Inbox: in, Card: card},
		"no card url": {Inbox: in, Ledger: led, Card: bad}, "bad skill": {Inbox: in, Ledger: led, Card: badSkill},
	} {
		if _, err := a2aapi.New(d); err == nil {
			t.Errorf("%s: New succeeded", name)
		}
	}
}

func TestTwoTasksOnOneSubjectShareTheirOutcome(t *testing.T) {
	// This documents the assumption the Inbox contract protects: GetTask reads the ledger by
	// subject, so an inbox that files two requests on one subject lets one approval finish both.
	r := start(t, nil)
	first := r.sendOK(t)
	second := uuid.MustParse(strings.TrimSpace(func() string {
		got := r.call(t, apitest.OutsideToken, "1.0", rpc("SendMessage", map[string]any{"message": map[string]any{
			"messageId": "m2", "role": "ROLE_USER", "parts": []any{data}}}))
		var res struct{ Task a2aapi.Task }
		_ = json.Unmarshal(got.Result, &res)
		return res.Task.ID
	}()))
	iv := r.Propose(t, "k1")
	if _, err := r.Gate.Approve(context.Background(), iv.ID, apitest.Person, "ok"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{first, second} {
		if got := r.task(t, id).Status.State; got != a2aapi.StateCompleted {
			t.Errorf("task %s = %s, want COMPLETED for both: they share a subject", id, got)
		}
	}
}

func TestSendMessageReplayAnswersTheCurrentState(t *testing.T) {
	r := start(t, nil)
	body := send(message(data))
	var first struct{ Task a2aapi.Task }
	if got := r.call(t, apitest.OutsideToken, "1.0", body); json.Unmarshal(got.Result, &first) != nil || first.Task.Status.State != a2aapi.StateSubmitted {
		t.Fatalf("first send: %+v", got)
	}
	iv := r.Propose(t, "k1")
	if _, err := r.Gate.Approve(context.Background(), iv.ID, apitest.Person, "ok"); err != nil {
		t.Fatal(err)
	}
	var again struct{ Task a2aapi.Task }
	got := r.call(t, apitest.OutsideToken, "1.0", body)
	if err := json.Unmarshal(got.Result, &again); err != nil || again.Task.ID != first.Task.ID || again.Task.Status.State != a2aapi.StateCompleted || len(again.Task.Artifacts) != 1 {
		t.Errorf("replay: %+v, want task %s COMPLETED", got, first.Task.ID)
	}
	if len(r.inbox.seen) != 1 {
		t.Errorf("the replay filed again: %d filings", len(r.inbox.seen))
	}
}

func TestCardURLMustBeAbsoluteHTTP(t *testing.T) {
	for _, u := range []string{"example.test/a2a", "/a2a", "ftp://example.test/a2a", "http://", "javascript:alert(1)", "http:///a2a"} {
		c := card
		c.URL = u
		if err := c.Validate(); err == nil {
			t.Errorf("url %q accepted", u)
		}
	}
	for _, u := range []string{"http://127.0.0.1:8080/a2a", "https://example.test/a2a"} {
		c := card
		c.URL = u
		if err := c.Validate(); err != nil {
			t.Errorf("url %q: %v", u, err)
		}
	}
}

func TestDecodeErrorsNameTheProblemWithoutEchoingValues(t *testing.T) {
	r := start(t, nil)
	for _, c := range []struct {
		name, body, want string
	}{
		{"params not an object", `{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":"zz-secret"}`, "SendMessage params are not valid: expected a JSON object"},
		{"params missing", `{"jsonrpc":"2.0","id":1,"method":"SendMessage"}`, "SendMessage params are missing"},
		{"parts of the wrong type", `{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{"message":{"parts":"zz-secret"}}}`, `SendMessage params are not valid: field "message.parts" has the wrong type`},
		{"id not a string", `{"jsonrpc":"2.0","id":1,"method":"GetTask","params":{"id":123456}}`, `GetTask params are not valid: field "id" has the wrong type`},
		{"no id", `{"jsonrpc":"2.0","id":1,"method":"GetTask","params":{}}`, "GetTask params need a task id"},
	} {
		got := r.call(t, apitest.OutsideToken, "1.0", c.body)
		if got.Error == nil || got.Error.Code != -32602 || got.Error.Message != c.want || strings.Contains(got.Raw, "secret") || strings.Contains(got.Raw, "123456") {
			t.Errorf("%s: %s, want -32602 %q", c.name, got.Raw, c.want)
		}
	}
}

// pagedLedger honours Before and Limit over rows ordered newest first.
type pagedLedger struct{ rows []gate.Intervention }

func (l pagedLedger) List(_ context.Context, f gate.Filter) ([]gate.Intervention, error) {
	rows := l.rows
	if f.Before != nil {
		for i, r := range rows {
			if r.ID == *f.Before {
				rows = rows[i+1:]
				break
			}
		}
	}
	if len(rows) > f.Limit {
		rows = rows[:f.Limit]
	}
	return rows, nil
}

func TestDecisiveIsTheNewestRowThatIsNotDenied(t *testing.T) {
	many := func(n int, last gate.Status) []gate.Intervention {
		rows := make([]gate.Intervention, 0, n+1)
		for i := 0; i < n; i++ {
			rows = append(rows, gate.Intervention{ID: uuid.New(), Status: gate.StatusDenied})
		}
		return append(rows, gate.Intervention{ID: uuid.New(), Status: last})
	}
	cases := []struct {
		name string
		rows []gate.Intervention
		want gate.Status // "": nil
	}{
		{"no row", nil, ""},
		{"denied over pending", []gate.Intervention{{ID: uuid.New(), Status: gate.StatusDenied}, {ID: uuid.New(), Status: gate.StatusPending}}, gate.StatusPending},
		{"denied over executed", []gate.Intervention{{ID: uuid.New(), Status: gate.StatusDenied}, {ID: uuid.New(), Status: gate.StatusExecuted}}, gate.StatusExecuted},
		{"denied alone", []gate.Intervention{{ID: uuid.New(), Status: gate.StatusDenied}}, gate.StatusDenied},
		{"past one page of denied rows", many(gate.MaxList+5, gate.StatusExpired), gate.StatusExpired},
	}
	for _, c := range cases {
		got, err := a2aapi.Decisive(context.Background(), pagedLedger{c.rows}, widget, apitest.Start)
		switch {
		case err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want == "" && got != nil, c.want != "" && (got == nil || got.Status != c.want):
			t.Errorf("%s: got %+v, want status %q", c.name, got, c.want)
		}
	}
}

func TestDecisiveReturnsTheLedgerError(t *testing.T) {
	if _, err := a2aapi.Decisive(context.Background(), errLedger{}, widget, apitest.Start); err == nil {
		t.Error("a ledger error was swallowed")
	}
}

type errLedger struct{}

func (errLedger) List(context.Context, gate.Filter) ([]gate.Intervention, error) {
	return nil, errors.New("down")
}
