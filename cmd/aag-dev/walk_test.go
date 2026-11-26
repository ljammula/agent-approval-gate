package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ljammula/agent-approval-gate/core/store/postgres/dbtest"
)

const (
	agentToken  = "dev-only-agent-a1-token-0000000000000001"
	personToken = "dev-only-person-p1-token-000000000000002"
)

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func session(t *testing.T, base, token string) *mcp.ClientSession {
	t.Helper()
	tr := &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearer{token}}, DisableStandaloneSSE: true}
	s, err := mcp.NewClient(&mcp.Implementation{Name: "walk", Version: "1"}, nil).Connect(context.Background(), tr, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// tool calls a tool and returns its JSON result, or the error text when the call failed.
func tool(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) (map[string]any, string) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, err.Error()
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		return nil, text
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%s result %q: %v", name, text, err)
	}
	return out, ""
}

func httpDo(t *testing.T, method, url, token, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

// checkReadTool checks that an agent can read a widget with get_widget and a person cannot.
func checkReadTool(t *testing.T, agent, person *mcp.ClientSession) {
	t.Helper()
	if w, errText := tool(t, agent, "get_widget", map[string]any{"id": "w1"}); errText != "" || w["state"] != "on" {
		t.Fatalf("get_widget = %v, %q; want w1 on", w, errText)
	}
	if _, got := tool(t, person, "get_widget", map[string]any{"id": "w1"}); got == "" {
		t.Error("get_widget with the person token succeeded, want a refusal")
	}
}

// TestWalkClaimProposeApproveExecuteFinish is the whole sequence in one process over Postgres: an
// agent claims a stuck widget's task and proposes a reset, a person approves over HTTP, the reset
// runs and the agent finishes. It also checks what each role is refused.
func TestWalkClaimProposeApproveExecuteFinish(t *testing.T) {
	pool := dbtest.NewPool(t)
	tokens, err := loadTokens("tokens.dev.json")
	if err != nil {
		t.Fatal(err)
	}
	app, err := newApp(pool, tokens, systemClock{})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)
	agent, person := session(t, srv.URL, agentToken), session(t, srv.URL, personToken)

	if _, got := tool(t, person, "claim_task", nil); got == "" {
		t.Error("claim with the person token succeeded, want a refusal")
	}
	claim, errText := tool(t, agent, "claim_task", nil)
	task, _ := claim["task"].(map[string]any)
	if errText != "" || task["kind"] != "stuck" || task["subject"].(map[string]any)["id"] != "w1" {
		t.Fatalf("claim_task = %v, %q; want the task for widget w1", claim, errText)
	}

	checkReadTool(t, agent, person)

	iv, errText := tool(t, agent, "propose", map[string]any{
		"kind": "reset", "subject": task["subject"], "reason": "widget is stuck on", "evidence": []string{"state on"},
		"expect": map[string]string{"state": "on"}, "client_key": "walk-1",
	})
	if errText != "" || iv["status"] != "pending_approval" {
		t.Fatalf("propose = %v, %q", iv, errText)
	}
	url := srv.URL + "/v1/interventions/" + iv["id"].(string)

	if code, got := httpDo(t, "GET", url, personToken, ""); code != 200 || got["status"] != "pending_approval" {
		t.Errorf("GET pending = %d %v", code, got)
	}
	if code, got := httpDo(t, "POST", url+"/approve", agentToken, `{"note":"self"}`); code != 403 {
		t.Errorf("approve with the agent token = %d %v, want 403", code, got)
	}
	if code, got := httpDo(t, "POST", url+"/approve", personToken, `{"note":"go ahead"}`); code != 200 || got["status"] != "executed" || got["decided_by"] != "p1" {
		t.Errorf("approve = %d %v, want executed by p1", code, got)
	}
	if code, got := httpDo(t, "GET", url, personToken, ""); code != 200 || got["status"] != "executed" || got["outcome"] != "ok" {
		t.Errorf("GET executed = %d %v", code, got)
	}
	if again, _ := tool(t, agent, "claim_task", nil); again["task"] != nil {
		if again["task"].(map[string]any)["subject"].(map[string]any)["id"] == "w1" {
			t.Errorf("w1 is off, but it has a new task: %v", again)
		}
	}
	done, errText := tool(t, agent, "finish_task", map[string]any{"task_id": task["id"], "outcome": "proposed", "note": "reset approved"})
	if errText != "" || done["outcome"] != "proposed" {
		t.Errorf("finish_task = %v, %q", done, errText)
	}
	if code, _ := httpDo(t, "GET", srv.URL+"/v1/interventions", "wrong-token-0000000000000000000000000", ""); code != 401 {
		t.Errorf("wrong token = %d, want 401", code)
	}
}
