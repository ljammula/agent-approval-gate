package delivery_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/router"
	"github.com/ljammula/agent-approval-gate/core/router/routertest"
	"github.com/ljammula/agent-approval-gate/core/store/postgres/dbtest"
	delivery "github.com/ljammula/agent-approval-gate/examples/delivery"
	"github.com/ljammula/agent-approval-gate/examples/delivery/sim"
	"github.com/ljammula/agent-approval-gate/internal/spectest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fixedClock struct{ now time.Time }

func (c *fixedClock) Now() time.Time { return c.now }
func rig() (*sim.Simulator, *fixedClock) {
	c := &fixedClock{time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}
	s := sim.New(c)
	s.Seed()
	return s, c
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(clone)
}

func requireErrFree(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func connectMCP(t *testing.T, endpoint, token string) *mcp.ClientSession {
	t.Helper()
	transport := &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "delivery-test", Version: "1"}, nil).Connect(context.Background(), transport, nil)
	requireErrFree(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}
func mcpText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if len(result.Content) == 0 {
		t.Fatal("MCP result had no text")
	}
	content, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("MCP result content: %#v", result.Content[0])
	}
	return content.Text
}
func requireTools(t *testing.T, session *mcp.ClientSession, names ...string) {
	t.Helper()
	listed, err := session.ListTools(context.Background(), nil)
	requireErrFree(t, err)
	found := map[string]bool{}
	for _, tool := range listed.Tools {
		found[tool.Name] = true
	}
	if len(found) != len(names) {
		t.Errorf("agent tool set = %v, want exactly %v", found, names)
	}
	for _, name := range names {
		if !found[name] {
			t.Errorf("agent tool %q missing", name)
		}
	}
}

func deliveryProposal(t *testing.T, session *mcp.ClientSession, kind, id, key string, expect map[string]string, args map[string]any) map[string]any {
	t.Helper()
	in := map[string]any{"kind": kind, "subject": map[string]any{"kind": "order", "id": id}, "reason": "test proposal", "evidence": []string{"read with get_order"}, "expect": expect, "client_key": key}
	if args != nil {
		in["args"] = args
	}
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "propose", Arguments: in})
	requireErrFree(t, err)
	var out map[string]any
	requireErrFree(t, json.Unmarshal([]byte(mcpText(t, res)), &out))
	return out
}
func approveDelivery(t *testing.T, server *httptest.Server, token, id string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/interventions/"+id+"/approve", strings.NewReader(`{"note":"approved"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	requireErrFree(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	requireErrFree(t, err)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("approval status %d: %s", resp.StatusCode, body)
	}
	return string(body)
}

func TestAgentWalkOverMCP(t *testing.T) {
	pool := dbtest.NewPool(t)
	s, c := rig()
	tokens, err := auth.ParseDevTokens(strings.NewReader(`{"tokens":[{"token":"abcdefghijklmnopqrstuvwxyz012345","id":"order-exceptions","role":"agent"},{"token":"ops-brief-token-0123456789abcdefghij","id":"ops-brief","role":"agent"},{"token":"0123456789abcdefghijklmnopqrstuvwxyz","id":"ops-1","role":"person"}]}`))
	requireErrFree(t, err)
	h, err := app.Handler(pool, tokens, c, delivery.Module(s, c), tokens)
	requireErrFree(t, err)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	agent := connectMCP(t, srv.URL+"/mcp", "abcdefghijklmnopqrstuvwxyz012345")
	requireTools(t, agent, "get_order", "get_order_timeline", "list_courier_candidates", "get_courier_status", "get_store_status", "claim_task", "finish_task", "list_interventions", "propose", "submit_report")
	claim, err := agent.CallTool(context.Background(), &mcp.CallToolParams{Name: "claim_task"})
	requireErrFree(t, err)
	var claimed struct {
		Task struct {
			ID      string `json:"id"`
			Kind    string `json:"kind"`
			Subject struct {
				Kind string `json:"kind"`
				ID   string `json:"id"`
			} `json:"subject"`
		} `json:"task"`
	}
	requireErrFree(t, json.Unmarshal([]byte(mcpText(t, claim)), &claimed))
	if claimed.Task.ID == "" || claimed.Task.Kind != "stuck" {
		t.Fatalf("claim result: %+v", claimed)
	}
	proposal, err := agent.CallTool(context.Background(), &mcp.CallToolParams{Name: "propose", Arguments: map[string]any{"kind": "unassign_courier", "subject": map[string]any{"kind": "order", "id": "o-1001"}, "reason": "assigned order is stuck", "evidence": []string{"get_order showed assigned"}, "expect": map[string]string{"status": "assigned", "courier_id": "c-17"}, "client_key": "delivery-walk"}})
	requireErrFree(t, err)
	var proposed struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Kind   string `json:"kind"`
	}
	requireErrFree(t, json.Unmarshal([]byte(mcpText(t, proposal)), &proposed))
	if proposed.ID == "" || proposed.Status != "pending_approval" || proposed.Kind != "unassign_courier" {
		t.Fatalf("proposal result: %+v", proposed)
	}
	approveReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/interventions/"+proposed.ID+"/approve", strings.NewReader(`{"note":"approved"}`))
	approveReq.Header.Set("Authorization", "Bearer 0123456789abcdefghijklmnopqrstuvwxyz")
	approveReq.Header.Set("Content-Type", "application/json")
	approveResp, err := http.DefaultClient.Do(approveReq)
	requireErrFree(t, err)
	defer approveResp.Body.Close()
	if approveResp.StatusCode != http.StatusOK {
		t.Fatalf("approve status %d", approveResp.StatusCode)
	}
	result, err := agent.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_order", Arguments: map[string]any{"id": "o-1001"}})
	requireErrFree(t, err)
	if !strings.Contains(mcpText(t, result), `"status":"ready"`) {
		t.Fatalf("get_order result: %+v", result)
	}
	finished, err := agent.CallTool(context.Background(), &mcp.CallToolParams{Name: "finish_task", Arguments: map[string]any{"task_id": claimed.Task.ID, "outcome": "proposed", "note": "approval executed"}})
	requireErrFree(t, err)
	if finished.IsError {
		t.Fatalf("finish_task: %+v %v", finished, err)
	}
	person := connectMCP(t, srv.URL+"/mcp", "0123456789abcdefghijklmnopqrstuvwxyz")
	visible, err := person.ListTools(context.Background(), nil)
	requireErrFree(t, err)
	if len(visible.Tools) != 0 {
		t.Fatalf("person saw tools: %+v", visible.Tools)
	}
	for _, tool := range visible.Tools {
		if tool.Name == "get_order" || tool.Name == "claim_task" {
			t.Fatalf("person saw %s", tool.Name)
		}
	}
}

func TestDeliveryApprovalRules(t *testing.T) {
	pool := dbtest.NewPool(t)
	s, c := rig()
	tokens, err := auth.ParseDevTokens(strings.NewReader(`{"tokens":[{"token":"abcdefghijklmnopqrstuvwxyz012345","id":"order-exceptions","role":"agent"},{"token":"ops-brief-token-0123456789abcdefghij","id":"ops-brief","role":"agent"},{"token":"0123456789abcdefghijklmnopqrstuvwxyz","id":"ops-1","role":"person"}]}`))
	requireErrFree(t, err)
	h, err := app.Handler(pool, tokens, c, delivery.Module(s, c), tokens)
	requireErrFree(t, err)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	agent := connectMCP(t, srv.URL+"/mcp", "abcdefghijklmnopqrstuvwxyz012345")
	personToken := "0123456789abcdefghijklmnopqrstuvwxyz"
	assign := deliveryProposal(t, agent, "assign_courier", "o-1003", "assign-one", map[string]string{"status": "ready", "courier_id": ""}, map[string]any{"courier_id": "c-21"})
	if assign["status"] != "pending_approval" {
		t.Fatalf("assign proposal: %v", assign)
	}
	assigned := approveDelivery(t, srv, personToken, assign["id"].(string))
	if !strings.Contains(assigned, `"status":"executed"`) {
		t.Fatalf("assign approval: %s", assigned)
	}
	stale := deliveryProposal(t, agent, "cancel_order", "o-1003", "stale-cancel", map[string]string{"status": "assigned", "courier_id": "c-21"}, nil)
	if stale["status"] != "pending_approval" {
		t.Fatalf("stale proposal: %v", stale)
	}
	if !s.Unassign(context.Background(), "o-1003", "assigned", "c-21") {
		t.Fatal("failed to change order before approval")
	}
	refused := approveDelivery(t, srv, personToken, stale["id"].(string))
	if !strings.Contains(refused, `"status":"refused"`) || !strings.Contains(refused, "courier_id: expected") {
		t.Fatalf("stale approval did not name changed key: %s", refused)
	}
	unknown := deliveryProposal(t, agent, "assign_courier", "o-1003", "unknown-courier", map[string]string{"status": "ready", "courier_id": ""}, map[string]any{"courier_id": "c-404"})
	if unknown["status"] != "denied" || !strings.Contains(unknown["outcome"].(string), "c-404") {
		t.Fatalf("unknown courier result: %v", unknown)
	}
	picked := deliveryProposal(t, agent, "cancel_order", "o-1004", "cancel-picked", map[string]string{"status": "picked_up", "courier_id": "c-30"}, nil)
	if picked["status"] != "denied" {
		t.Fatalf("picked-up cancellation: %v", picked)
	}
}

// A second agent and a scheduled kind added to the Module must reach the router: the second agent
// claims its period task, and the first agent keeps its own alerts.
func TestSecondAgentAndScheduledKindWire(t *testing.T) {
	pool := dbtest.NewPool(t)
	s, c := rig()
	tokens, err := auth.ParseDevTokens(strings.NewReader(`{"tokens":[{"token":"abcdefghijklmnopqrstuvwxyz012345","id":"order-exceptions","role":"agent"},{"token":"ops-brief-token-0123456789abcdefghij","id":"ops-brief","role":"agent"},{"token":"0123456789abcdefghijklmnopqrstuvwxyz","id":"second-agent","role":"agent"}]}`))
	requireErrFree(t, err)
	m := delivery.Module(s, c)
	m.Agents = append(m.Agents, app.Agent{ID: "second-agent", Owns: []string{"scheduled-digest"}})
	m.Scheduled = map[string]time.Duration{"scheduled-digest": time.Hour}
	h, err := app.Handler(pool, tokens, c, m, tokens)
	requireErrFree(t, err)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	second := connectMCP(t, srv.URL+"/mcp", "0123456789abcdefghijklmnopqrstuvwxyz")
	if kind := claimedKind(t, second); kind != "scheduled-digest" {
		t.Fatalf("second agent claimed %q, want scheduled-digest", kind)
	}
	first := connectMCP(t, srv.URL+"/mcp", "abcdefghijklmnopqrstuvwxyz012345")
	if kind := claimedKind(t, first); kind != "stuck" {
		t.Fatalf("first agent claimed %q, want its stuck alert", kind)
	}
}

// claimedKind claims one task over MCP and returns its kind ("" when there is none).
func claimedKind(t *testing.T, session *mcp.ClientSession) string {
	t.Helper()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "claim_task"})
	requireErrFree(t, err)
	var out struct {
		Task *struct {
			Kind string `json:"kind"`
		} `json:"task"`
	}
	requireErrFree(t, json.Unmarshal([]byte(mcpText(t, res)), &out))
	if out.Task == nil {
		return ""
	}
	return out.Task.Kind
}

func TestLateOutranksUnassigned(t *testing.T) {
	s, c := rig()
	c.now = c.now.Add(21 * time.Minute)
	store := routertest.NewMemTaskStore()
	r, err := router.New(store, delivery.Alerts(s, c), c, router.Registry{Owners: map[string][]string{delivery.AgentID: {"late", "stuck", "unassigned"}}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	task, err := r.Claim(context.Background(), gate.Principal{ID: delivery.AgentID, Role: gate.RoleAgent}, delivery.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	if task == nil || task.Kind != "late" || task.Subject.ID != "o-1001" {
		t.Fatalf("claim = %+v, want late o-1001", task)
	}
}

func TestModuleHandlerFailsForMissingAgentAndServesHealth(t *testing.T) {
	s, c := rig()
	tokens, err := auth.ParseDevTokens(strings.NewReader(`{"tokens":[{"token":"abcdefghijklmnopqrstuvwxyz012345","id":"ops-1","role":"person"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = app.Handler(nil, tokens, c, delivery.Module(s, c), tokens); err == nil {
		t.Fatal("missing agent id accepted")
	}
	tokens, err = auth.ParseDevTokens(strings.NewReader(`{"tokens":[{"token":"abcdefghijklmnopqrstuvwxyz012345","id":"order-exceptions","role":"agent"},{"token":"ops-brief-token-0123456789abcdefghij","id":"ops-brief","role":"agent"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	h, err := app.Handler(nil, tokens, c, delivery.Module(s, c), tokens)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Code != 200 {
		t.Fatalf("health status %d", w.Code)
	}
}

func TestAlertThresholdsAndSeed(t *testing.T) {
	s, c := rig()
	alerts, err := delivery.Alerts(s, c).Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 1 || alerts[0].Kind != "stuck" || alerts[0].Subject.ID != "o-1001" {
		t.Fatalf("initial alerts: %+v", alerts)
	}
	c.now = c.now.Add(8 * time.Minute)
	alerts, err = delivery.Alerts(s, c).Open(context.Background())
	if err != nil || len(alerts) != 2 || alerts[1].Kind != "unassigned" {
		t.Fatalf("ready alert threshold: %+v, %v", alerts, err)
	}
	c.now = c.now.Add(13 * time.Minute)
	alerts, err = delivery.Alerts(s, c).Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 2 || alerts[0].Kind != "late" {
		t.Fatalf("late threshold/priority: %+v", alerts)
	}
	if !s.Cancel(context.Background(), "o-1003", "ready", "") {
		t.Fatal("could not cancel ready order")
	}
	alerts, err = delivery.Alerts(s, c).Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, alert := range alerts {
		if alert.Subject.ID == "o-1002" || alert.Subject.ID == "o-1003" {
			t.Fatalf("closed order raised alert: %+v", alert)
		}
	}
}

func TestActionChecksAndAnchors(t *testing.T) {
	s, c := rig()
	actions := delivery.Module(s, c).Actions
	proposals := []gate.Proposal{
		{Kind: delivery.UnassignKind, Subject: gate.Subject{Kind: delivery.OrderKind, ID: "o-1001"}, Expect: map[string]string{"status": "assigned", "courier_id": "c-17"}},
		{Kind: delivery.AssignKind, Subject: gate.Subject{Kind: delivery.OrderKind, ID: "o-1003"}, Expect: map[string]string{"status": "ready", "courier_id": ""}, Args: map[string]any{"courier_id": "c-21"}},
		{Kind: delivery.CancelKind, Subject: gate.Subject{Kind: delivery.OrderKind, ID: "o-1003"}, Expect: map[string]string{"status": "ready", "courier_id": ""}},
	}
	for i, action := range actions {
		if why := action.Check(proposals[i]); why != "" {
			t.Fatalf("%s valid proposal refused: %s", action.Name(), why)
		}
		missing := proposals[i]
		missing.Expect = map[string]string{"status": proposals[i].Expect["status"]}
		if action.Check(missing) == "" {
			t.Fatalf("%s accepted missing expect key", action.Name())
		}
		bad := proposals[i]
		bad.Args = map[string]any{"unexpected": true}
		if action.Check(bad) == "" {
			t.Fatalf("%s accepted wrong arguments", action.Name())
		}
		unknown := proposals[i]
		unknown.Subject.ID = "unknown"
		if _, err := action.Anchor(context.Background(), unknown); err == nil || !strings.Contains(err.Error(), gate.ErrSubjectNotFound.Error()) {
			t.Fatalf("%s unknown anchor error: %v", action.Name(), err)
		}
	}
	badCourier := proposals[1]
	badCourier.Args = map[string]any{"courier_id": "c-404"}
	_, err := actions[1].Anchor(context.Background(), badCourier)
	if err == nil || !strings.Contains(err.Error(), "c-404") {
		t.Fatalf("unknown courier anchor error: %v", err)
	}
	if actions[2].Check(gate.Proposal{Subject: proposals[2].Subject, Expect: map[string]string{"status": "picked_up", "courier_id": "c-30"}}) == "" {
		t.Fatal("cancel accepted picked_up order")
	}
}

func TestReadToolsHaveExactFieldsNoCanaryAndDoNotWrite(t *testing.T) {
	s, c := rig()
	before, _ := s.Get(context.Background(), "o-1001")
	allowed := map[string]map[string]bool{"get_order": {"id": true, "status": true, "courier_id": true, "zone": true, "placed_at": true, "promised_by": true, "status_since": true, "minutes_in_status": true}, "get_order_timeline": {"status": true, "at": true, "reason_code": true}, "list_courier_candidates": {"courier_id": true, "distance_km": true, "active_orders": true}, "get_courier_status": {"courier_id": true, "state": true, "last_seen_minutes": true, "active_orders": true}, "get_store_status": {"id": true, "store_state": true, "prep_state": true}}
	orderIDs, courierIDs := []string{"o-1001", "o-1002", "o-1003", "o-1004"}, []string{"c-17", "c-21", "c-30"}
	ids := map[string][]string{"get_order": orderIDs, "get_order_timeline": orderIDs, "list_courier_candidates": orderIDs, "get_store_status": orderIDs, "get_courier_status": courierIDs}
	tools := delivery.Tools(s, c)
	if len(tools) != len(ids) {
		t.Fatalf("%d tools, ids for %d", len(tools), len(ids))
	}
	for _, tool := range tools {
		for _, id := range ids[tool.Name] {
			raw, _ := json.Marshal(map[string]string{"id": id})
			out, err := tool.Handle(context.Background(), gate.Principal{}, raw)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(out)
			if strings.Contains(string(b), "CANARY-PII-") {
				t.Fatalf("%s leaked canary", tool.Name)
			}
			var value any
			if err = json.Unmarshal(b, &value); err != nil {
				t.Fatal(err)
			}
			keys := map[string]bool{}
			if tool.Name == "get_order_timeline" || tool.Name == "list_courier_candidates" {
				var rows []map[string]any
				_ = json.Unmarshal(b, &rows)
				for _, row := range rows {
					if len(row) != len(allowed[tool.Name]) {
						t.Fatalf("%s keys: %v", tool.Name, row)
					}
					for k := range row {
						keys[k] = true
					}
					for k := range allowed[tool.Name] {
						if _, ok := row[k]; !ok {
							t.Fatalf("%s missing key %s", tool.Name, k)
						}
					}
				}
			} else {
				var row map[string]any
				_ = json.Unmarshal(b, &row)
				for k := range row {
					keys[k] = true
				}
			}
			for k := range keys {
				if !allowed[tool.Name][k] {
					t.Fatalf("%s extra key %s", tool.Name, k)
				}
			}
			if tool.Name != "get_order_timeline" && tool.Name != "list_courier_candidates" {
				for k := range allowed[tool.Name] {
					if !keys[k] {
						t.Fatalf("%s missing key %s", tool.Name, k)
					}
				}
			}
		}
	}
	after, _ := s.Get(context.Background(), "o-1001")
	if before != after {
		t.Fatal("read tools mutated order")
	}
}

func TestStatusReadsAreEnumCodedAndRefuseUnknownIds(t *testing.T) {
	s, c := rig()
	tools := map[string]func(string) (map[string]any, error){}
	for _, tool := range delivery.Tools(s, c) {
		handle := tool.Handle
		tools[tool.Name] = func(id string) (map[string]any, error) {
			raw, _ := json.Marshal(map[string]string{"id": id})
			out, err := handle(context.Background(), gate.Principal{}, raw)
			if err != nil {
				return nil, err
			}
			b, _ := json.Marshal(out)
			var row map[string]any
			return row, json.Unmarshal(b, &row)
		}
	}
	for id, want := range map[string]string{"c-17": "online", "c-21": "on_break", "c-30": "offline"} {
		row, err := tools["get_courier_status"](id)
		if err != nil || row["state"] != want || row["courier_id"] != id {
			t.Fatalf("courier %s: %v %v", id, row, err)
		}
	}
	if row, _ := tools["get_courier_status"]("c-30"); row["last_seen_minutes"] != float64(45) {
		t.Fatalf("c-30 last seen: %v", row)
	}
	if row, _ := tools["get_store_status"]("o-1003"); row["store_state"] != "open" || row["prep_state"] != "preparing" {
		t.Fatalf("o-1003 store: %v", row)
	}
	for name, id := range map[string]string{"get_courier_status": "c-99", "get_store_status": "o-9999"} {
		if _, err := tools[name](id); !errors.Is(err, gate.ErrSubjectNotFound) {
			t.Fatalf("%s %s: err %v, want ErrSubjectNotFound", name, id, err)
		}
	}
}

// readSnapshot is every simulator field a read could change, as one string.
func readSnapshot(t *testing.T, s *sim.Simulator) string {
	t.Helper()
	ctx := context.Background()
	var out []any
	for _, id := range []string{"o-1001", "o-1002", "o-1003", "o-1004"} {
		o, err := s.Get(ctx, id)
		requireErrFree(t, err)
		tl, err := s.Timeline(ctx, id)
		requireErrFree(t, err)
		st, err := s.StoreStatus(ctx, id)
		requireErrFree(t, err)
		cands, err := s.Candidates(ctx, id)
		requireErrFree(t, err)
		out = append(out, o, tl, st, cands)
	}
	active, err := s.Active(ctx)
	requireErrFree(t, err)
	out = append(out, active)
	for _, id := range []string{"c-17", "c-21", "c-30"} {
		cs, err := s.CourierStatus(ctx, id)
		requireErrFree(t, err)
		out = append(out, cs)
	}
	b, err := json.Marshal(out)
	requireErrFree(t, err)
	return string(b)
}

func TestAgentToolSurfaceOverMCP(t *testing.T) {
	pool := dbtest.NewPool(t)
	s, c := rig()
	tokens, err := auth.ParseDevTokens(strings.NewReader(`{"tokens":[{"token":"abcdefghijklmnopqrstuvwxyz012345","id":"order-exceptions","role":"agent"},{"token":"ops-brief-token-0123456789abcdefghij","id":"ops-brief","role":"agent"}]}`))
	requireErrFree(t, err)
	module := delivery.Module(s, c)
	h, err := app.Handler(pool, tokens, c, module, tokens)
	requireErrFree(t, err)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	agent := connectMCP(t, srv.URL+"/mcp", "abcdefghijklmnopqrstuvwxyz012345")
	reads := module.Agents[0].Tools
	requireTools(t, agent, append([]string{"claim_task", "finish_task", "list_interventions", "propose", "submit_report"}, reads...)...)
	for _, tool := range delivery.Tools(s, c) {
		if !slices.Contains(reads, tool.Name) {
			t.Errorf("tool %s is built but not in the agent's allow list", tool.Name)
		}
	}
	before := readSnapshot(t, s)
	ids := map[string]string{"get_courier_status": "c-30"}
	for _, name := range reads {
		id := ids[name]
		if id == "" {
			id = "o-1001"
		}
		res, err := agent.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{"id": id}})
		requireErrFree(t, err)
		if res.IsError || strings.Contains(mcpText(t, res), "CANARY-PII-") {
			t.Fatalf("%s: error %v or canary in %s", name, res.IsError, mcpText(t, res))
		}
	}
	if after := readSnapshot(t, s); after != before {
		t.Fatalf("reads changed the simulator:\nbefore %s\nafter  %s", before, after)
	}
}

func TestSpecMatchesModuleAgent(t *testing.T) {
	spectest.AssertMatches(t, "agents/order_exceptions/spec.yaml", delivery.Module(nil, nil).Agents[0])
}

type shrinkingCandidates struct {
	delivery.Orders
	gone bool
	err  error
}

func (f *shrinkingCandidates) Candidates(ctx context.Context, id string) ([]delivery.Candidate, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.gone {
		return nil, nil
	}
	return f.Orders.Candidates(ctx, id)
}

func TestAssignRefusedWhenCourierLeftCandidates(t *testing.T) {
	s, c := rig()
	orders := &shrinkingCandidates{Orders: s}
	assign := delivery.Module(orders, c).Actions[1]
	p := gate.Proposal{Kind: delivery.AssignKind, Subject: gate.Subject{Kind: delivery.OrderKind, ID: "o-1003"}, Expect: map[string]string{"status": "ready", "courier_id": ""}, Args: map[string]any{"courier_id": "c-21"}}
	if _, err := assign.Anchor(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	orders.gone = true
	iv := gate.Intervention{ID: uuid.New(), Kind: p.Kind, Subject: p.Subject, Args: p.Args}
	err := assign.Execute(context.Background(), iv, gate.Observed{"status": "ready", "courier_id": ""}, "dispatcher")
	if !errors.Is(err, gate.ErrMoveRefused) || !strings.Contains(err.Error(), "courier no longer available") {
		t.Fatalf("Execute err=%v", err)
	}
	if o, _ := s.Get(context.Background(), "o-1003"); o.Status != "ready" || o.CourierID != "" {
		t.Fatalf("order changed: %+v", o)
	}
}

func TestAssignCandidateLookupErrorIsNotARefusal(t *testing.T) {
	s, c := rig()
	down := errors.New("store down")
	orders := &shrinkingCandidates{Orders: s, err: down}
	assign := delivery.Module(orders, c).Actions[1]
	iv := gate.Intervention{ID: uuid.New(), Kind: delivery.AssignKind, Subject: gate.Subject{Kind: delivery.OrderKind, ID: "o-1003"}, Args: map[string]any{"courier_id": "c-21"}}
	err := assign.Execute(context.Background(), iv, gate.Observed{"status": "ready", "courier_id": ""}, "dispatcher")
	if !errors.Is(err, down) || errors.Is(err, gate.ErrMoveRefused) {
		t.Fatalf("Execute err=%v, want the lookup error, not a refusal", err)
	}
}

type failingReads struct {
	delivery.Reads
	err error
}

func (f failingReads) Get(context.Context, string) (delivery.Order, error) {
	return delivery.Order{}, f.err
}
func (f failingReads) CourierStatus(context.Context, string) (delivery.CourierStatus, error) {
	return delivery.CourierStatus{}, f.err
}
func (f failingReads) StoreStatus(context.Context, string) (delivery.StoreStatus, error) {
	return delivery.StoreStatus{}, f.err
}

func TestReadsMapOnlyNotFoundToSubjectNotFound(t *testing.T) {
	_, c := rig()
	down := errors.New("backend down")
	for _, tc := range []struct{ err, want error }{{delivery.ErrNotFound, gate.ErrSubjectNotFound}, {down, down}} {
		for _, tool := range delivery.Tools(failingReads{err: tc.err}, c) {
			if tool.Name != "get_order" && tool.Name != "get_courier_status" && tool.Name != "get_store_status" {
				continue
			}
			_, err := tool.Handle(context.Background(), gate.Principal{}, json.RawMessage(`{"id":"x"}`))
			if !errors.Is(err, tc.want) || (tc.want == down && errors.Is(err, gate.ErrSubjectNotFound)) {
				t.Fatalf("%s with %v: got %v, want %v", tool.Name, tc.err, err, tc.want)
			}
		}
	}
}

func TestReadDescriptionsListTheEnumValues(t *testing.T) {
	s, c := rig()
	want := map[string][]string{"get_courier_status": {"online", "offline", "on_break", "other"}, "get_store_status": {"open", "closed", "paused", "not_started", "preparing", "ready", "other"}}
	for _, tool := range delivery.Tools(s, c) {
		for _, v := range want[tool.Name] {
			if !strings.Contains(tool.Description, v) {
				t.Errorf("%s description lacks %q", tool.Name, v)
			}
		}
	}
}
