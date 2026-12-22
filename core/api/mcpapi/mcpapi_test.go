package mcpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ljammula/agent-approval-gate/core/api/apitest"
	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// serve mounts the MCP endpoint behind the rig's tokens.
func serve(t *testing.T, r *apitest.Rig, cfg mcpapi.Config) *httptest.Server {
	t.Helper()
	h, err := mcpapi.New(mcpapi.Deps{Gate: r.Gate, Router: r.Router, Reports: r.Reports, Ledger: r.Gate}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return serveHandler(t, r, h)
}

// serveHandler mounts an MCP handler behind the rig's tokens.
func serveHandler(t *testing.T, r *apitest.Rig, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(auth.Require(r.Tokens)(h))
	t.Cleanup(srv.Close)
	return srv
}

func connect(t *testing.T, srv *httptest.Server, token string) *mcp.ClientSession {
	t.Helper()
	tr := &mcp.StreamableClientTransport{Endpoint: srv.URL, HTTPClient: &http.Client{Transport: bearer{token}}, DisableStandaloneSSE: true}
	s, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), tr, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func toolNames(t *testing.T, s *mcp.ClientSession) []string {
	t.Helper()
	res, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

// invoke calls a tool and returns its JSON result, or the error text of a tool error or refusal.
func invoke(t *testing.T, s *mcp.ClientSession, tool string, args map[string]any) (map[string]any, string) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return nil, err.Error()
	}
	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	if res.IsError {
		return nil, text
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%s result %q: %v", tool, text, err)
	}
	return out, ""
}

func proposeArgs(key string) map[string]any {
	return map[string]any{
		"kind": "reset", "subject": map[string]any{"kind": "widget", "id": "w1"}, "reason": "stuck",
		"evidence": []string{"seen on"}, "expect": map[string]string{"state": "on"}, "client_key": key,
	}
}

func TestNoOrWrongTokenIs401OnMcp(t *testing.T) {
	srv := serve(t, apitest.NewRig(t), mcpapi.Config{})
	for _, token := range []string{"", "wrong-token-0123456789abcdef012345"} {
		req, _ := http.NewRequest("POST", srv.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Errorf("token %q = %d, want 401", token, resp.StatusCode)
		}
	}
	// Mounted without the middleware, the endpoint still refuses.
	h, err := mcpapi.New(mcpapi.Deps{}, mcpapi.Config{})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/", nil))
	if rec.Code != 401 || rec.Header().Get("Content-Type") != "application/json" ||
		rec.Header().Get("WWW-Authenticate") != `Bearer realm="aag"` || rec.Body.String() != `{"error":"unauthenticated"}`+"\n" {
		t.Errorf("no principal = %d type %q challenge %q body %q", rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("WWW-Authenticate"), rec.Body.String())
	}
}

func TestAgentClaimsProposesReportsAndFinishes(t *testing.T) {
	r := apitest.NewRig(t)
	s := connect(t, serve(t, r, mcpapi.Config{}), apitest.AgentToken)
	want := []string{"claim_task", "finish_task", "list_interventions", "propose", "submit_report"}
	if got := toolNames(t, s); !slices.Equal(got, want) {
		t.Fatalf("tools = %v, want %v", got, want)
	}

	claim, errText := invoke(t, s, "claim_task", nil)
	task, _ := claim["task"].(map[string]any)
	if errText != "" || task["kind"] != "stuck" || task["priority"] != float64(5) ||
		task["subject"].(map[string]any)["id"] != "w1" || task["payload"].(map[string]any)["state"] != "on" {
		t.Fatalf("claim_task = %v, %q", claim, errText)
	}
	taskID := task["id"].(string)
	if again, _ := invoke(t, s, "claim_task", nil); again["task"] != nil {
		t.Errorf("second claim = %v, want no task (the alert is claimed)", again)
	}

	iv, errText := invoke(t, s, "propose", proposeArgs("k1"))
	if errText != "" || iv["status"] != "pending_approval" || iv["proposed_by"] != "a1" || iv["kind"] != "reset" {
		t.Fatalf("propose = %v, %q", iv, errText)
	}
	ledger, errText := invoke(t, s, "list_interventions", map[string]any{"subject_kind": "widget", "subject_id": "w1"})
	items, _ := ledger["interventions"].([]any)
	if errText != "" || len(items) != 1 || items[0].(map[string]any)["id"] != iv["id"] {
		t.Errorf("list_interventions = %v, %q", ledger, errText)
	}
	for _, banned := range []string{"reason", "evidence", "decision_note", "outcome", "args"} {
		if _, has := items[0].(map[string]any)[banned]; has {
			t.Errorf("list_interventions entry has %q, want coded fields only", banned)
		}
	}
	empty, _ := invoke(t, s, "list_interventions", map[string]any{"subject_kind": "widget", "subject_id": "w9"})
	if got, _ := empty["interventions"].([]any); len(got) != 0 {
		t.Errorf("ledger of another subject = %v, want empty", empty)
	}

	rep, errText := invoke(t, s, "submit_report", map[string]any{"task_id": taskID, "title": "Stuck widget", "body": "w1 was stuck", "evidence": []string{"seen on"}})
	if errText != "" || rep["title"] != "Stuck widget" || rep["task_id"] != taskID || rep["agent"] != "a1" {
		t.Errorf("submit_report = %v, %q", rep, errText)
	}
	done, errText := invoke(t, s, "finish_task", map[string]any{"task_id": taskID, "outcome": "proposed", "note": "asked for a reset"})
	if errText != "" || done["outcome"] != "proposed" {
		t.Errorf("finish_task = %v, %q", done, errText)
	}
	if _, errText := invoke(t, s, "finish_task", map[string]any{"task_id": taskID, "outcome": "proposed"}); errText != "task already finished" {
		t.Errorf("second finish = %q, want %q", errText, "task already finished")
	}
}

func TestToolErrorsCarryTheTableTextAndNeverInternals(t *testing.T) {
	r := apitest.NewRig(t)
	s := connect(t, serve(t, r, mcpapi.Config{}), apitest.AgentToken)
	for name, c := range map[string]struct {
		tool string
		args map[string]any
		want string
	}{
		"unknown task":   {"finish_task", map[string]any{"task_id": uuid.NewString(), "outcome": "proposed"}, "task not found"},
		"bad outcome":    {"finish_task", map[string]any{"task_id": uuid.NewString(), "outcome": "maybe"}, "outcome must be proposed, waited, escalated, reported or failed"},
		"bad task id":    {"finish_task", map[string]any{"task_id": "nope", "outcome": "failed"}, "bad request: task_id is not a UUID"},
		"report no task": {"submit_report", map[string]any{"task_id": uuid.NewString(), "title": "t", "body": "b", "evidence": []string{"e"}}, "task not found"},
		"ledger no key":  {"list_interventions", map[string]any{"subject_kind": "widget", "subject_id": ""}, "bad request: subject_kind and subject_id are required"},
	} {
		if _, got := invoke(t, s, c.tool, c.args); got != c.want {
			t.Errorf("%s: error = %q, want %q", name, got, c.want)
		}
	}
}

func TestPersonSeesNoToolsAndCannotCall(t *testing.T) {
	r := apitest.NewRig(t)
	srv := serve(t, r, mcpapi.Config{})
	s := connect(t, srv, apitest.PersonToken)
	if got := toolNames(t, s); len(got) != 0 {
		t.Errorf("person tools = %v, want none", got)
	}
	for _, tool := range []string{"claim_task", "propose", "finish_task"} {
		out, errText := invoke(t, s, tool, proposeArgs("k1"))
		if out != nil || errText == "" {
			t.Errorf("person calling %s = %v, %q; want a refusal", tool, out, errText)
		}
	}
	if got, _ := r.Gate.List(context.Background(), gate.Filter{}); len(got) != 0 {
		t.Errorf("a person's call stored %d interventions", len(got))
	}
}

func echoTool(name string) mcpapi.Tool {
	return mcpapi.Tool{
		Name: name, Description: "echoes the caller", InputSchema: map[string]any{"type": "object"},
		Handle: func(_ context.Context, by gate.Principal, _ json.RawMessage) (any, error) {
			return map[string]string{"caller": by.ID}, nil
		},
	}
}

func TestExtraToolNeedsAnAllowEntry(t *testing.T) {
	r := apitest.NewRig(t)
	cfg := mcpapi.Config{Extra: []mcpapi.Tool{echoTool("echo"), echoTool("secret")}, Allow: map[string][]string{"a1": {"echo"}}}
	srv := serve(t, r, cfg)

	a1 := connect(t, srv, apitest.AgentToken)
	if got := toolNames(t, a1); !slices.Contains(got, "echo") || slices.Contains(got, "secret") {
		t.Errorf("a1 tools = %v, want echo and not secret", got)
	}
	if out, errText := invoke(t, a1, "echo", nil); errText != "" || out["caller"] != "a1" {
		t.Errorf("a1 echo = %v, %q", out, errText)
	}
	if out, errText := invoke(t, a1, "secret", nil); out != nil || errText == "" {
		t.Errorf("a1 secret = %v, %q; want a refusal", out, errText)
	}

	a2 := connect(t, srv, apitest.Agent2Token)
	if got := toolNames(t, a2); slices.Contains(got, "echo") || slices.Contains(got, "secret") || len(got) != 5 {
		t.Errorf("a2 tools = %v, want the five core tools only", got)
	}
	if out, errText := invoke(t, a2, "echo", nil); out != nil || errText == "" {
		t.Errorf("a2 echo = %v, %q; want a refusal", out, errText)
	}
	p := connect(t, srv, apitest.PersonToken)
	if got := toolNames(t, p); len(got) != 0 {
		t.Errorf("person tools = %v, want none even with extras", got)
	}
}

func TestExtraToolErrorsStayInsideTheTable(t *testing.T) {
	r := apitest.NewRig(t)
	boom := mcpapi.Tool{Name: "boom", InputSchema: map[string]any{"type": "object"},
		Handle: func(context.Context, gate.Principal, json.RawMessage) (any, error) {
			return nil, errors.New("dial tcp 10.0.0.1:5432: refused")
		}}
	s := connect(t, serve(t, r, mcpapi.Config{Extra: []mcpapi.Tool{boom}, Allow: map[string][]string{"a1": {"boom"}}}), apitest.AgentToken)
	if _, got := invoke(t, s, "boom", nil); got != "internal" {
		t.Errorf("error = %q, want internal", got)
	}
}

func TestConfigRefusesBadExtras(t *testing.T) {
	for name, cfg := range map[string]mcpapi.Config{
		"core name":     {Extra: []mcpapi.Tool{echoTool("propose")}},
		"duplicate":     {Extra: []mcpapi.Tool{echoTool("x"), echoTool("x")}},
		"no handler":    {Extra: []mcpapi.Tool{{Name: "x", InputSchema: map[string]any{"type": "object"}}}},
		"unknown allow": {Allow: map[string][]string{"a1": {"missing"}}},
	} {
		if _, err := mcpapi.New(mcpapi.Deps{}, cfg); err == nil {
			t.Errorf("%s: New succeeded, want an error", name)
		}
	}
}

func TestProposeReturnsTheStoredIntervention(t *testing.T) {
	r := apitest.NewRig(t)
	s := connect(t, serve(t, r, mcpapi.Config{}), apitest.AgentToken)
	pending, errText := invoke(t, s, "propose", proposeArgs("k1"))
	stored, err := r.Gate.List(context.Background(), gate.Filter{})
	if errText != "" || err != nil || len(stored) != 1 || pending["id"] != stored[0].ID.String() || pending["status"] != "pending_approval" ||
		pending["expect"].(map[string]any)["state"] != "on" || pending["client_key"] != "k1" {
		t.Fatalf("pending propose = %v, %q; stored %v, %v", pending, errText, stored, err)
	}

	bad := proposeArgs("k2")
	bad["kind"] = "bogus"
	bad["subject"] = map[string]any{"kind": "widget", "id": "w2"}
	denied, errText := invoke(t, s, "propose", bad)
	if errText != "" || denied["status"] != "denied" || denied["outcome"] != `unknown action kind "bogus"` || denied["decided_by"] != "gate" {
		t.Errorf("denied propose = %v, %q", denied, errText)
	}

	noKey := proposeArgs("")
	if _, got := invoke(t, s, "propose", noKey); !strings.HasPrefix(got, "invalid proposal") {
		t.Errorf("propose without a key = %q, want an invalid proposal error", got)
	}
}

func TestProposeRetryWithTheSameKeyReturnsTheSameIntervention(t *testing.T) {
	r := apitest.NewRig(t)
	s := connect(t, serve(t, r, mcpapi.Config{}), apitest.AgentToken)
	first, _ := invoke(t, s, "propose", proposeArgs("same-key"))
	second, errText := invoke(t, s, "propose", proposeArgs("same-key"))
	if errText != "" || first["id"] == nil || second["id"] != first["id"] {
		t.Errorf("retry = %v, %q; want id %v", second, errText, first["id"])
	}
	if got, _ := r.Gate.List(context.Background(), gate.Filter{}); len(got) != 1 {
		t.Errorf("a retry stored %d interventions, want 1", len(got))
	}
}

func idTool(calls *int) mcpapi.Tool {
	return mcpapi.Tool{
		Name: "widget_lookup", Description: "reads one widget",
		InputSchema: map[string]any{
			"type": "object", "required": []string{"id"}, "additionalProperties": false,
			"properties": map[string]any{"id": map[string]any{"type": "string"}},
		},
		Handle: func(_ context.Context, _ gate.Principal, args json.RawMessage) (any, error) {
			*calls++
			return map[string]string{"args": string(args)}, nil
		},
	}
}

func TestExtraToolArgumentsAreCheckedAgainstItsSchema(t *testing.T) {
	r := apitest.NewRig(t)
	calls := 0
	s := connect(t, serve(t, r, mcpapi.Config{Extra: []mcpapi.Tool{idTool(&calls)}, Allow: map[string][]string{"a1": {"widget_lookup"}}}), apitest.AgentToken)

	for name, args := range map[string]string{
		"missing id": `{}`, "id is a number": `{"id":123}`, "not an object": `[1]`, "a string": `"w1"`,
	} {
		res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "widget_lookup", Arguments: json.RawMessage(args)})
		if err != nil {
			t.Errorf("%s: protocol error %v, want a tool error", name, err)
			continue
		}
		text := ""
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				text += tc.Text
			}
		}
		if !res.IsError || !strings.Contains(text, "arguments") {
			t.Errorf("%s: isError=%v text=%q, want a tool error naming the arguments", name, res.IsError, text)
		}
	}
	if calls != 0 {
		t.Fatalf("Handle ran %d times for refused arguments, want 0", calls)
	}
	out, errText := invoke(t, s, "widget_lookup", map[string]any{"id": "w1"})
	if errText != "" || out["args"] != `{"id":"w1"}` || calls != 1 {
		t.Errorf("valid call = %v, %q, calls %d; want args {\"id\":\"w1\"} and 1 call", out, errText, calls)
	}
}

func TestConfigRefusesASchemaThatDoesNotResolve(t *testing.T) {
	bad := echoTool("bad")
	bad.InputSchema = map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"$ref": "#/$defs/missing"}}}
	if _, err := mcpapi.New(mcpapi.Deps{}, mcpapi.Config{Extra: []mcpapi.Tool{bad}}); err == nil {
		t.Error("a schema with an unresolvable $ref was accepted")
	}
}
