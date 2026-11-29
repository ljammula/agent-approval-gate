package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
	"github.com/ljammula/agent-approval-gate/core/outcome"
	"github.com/ljammula/agent-approval-gate/core/store/postgres"
	"github.com/ljammula/agent-approval-gate/core/store/postgres/dbtest"
)

// httpDoList GETs a JSON list.
func httpDoList(t *testing.T, url, token string) (int, []map[string]any) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out []map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// TestResetOutcomeIsMetAMinuteAfterTheReset executes a reset, sweeps before and after its
// one-minute goal deadline on a fixed clock, and reads the outcome the sweep recorded.
func TestResetOutcomeIsMetAMinuteAfterTheReset(t *testing.T) {
	pool := dbtest.NewPool(t)
	tokens, err := loadTokens("tokens.dev.json")
	if err != nil {
		t.Fatal(err)
	}
	clk := gatetest.NewFixedClock(time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC))
	built, err := buildApp(pool, tokens, clk)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(built.Handler)
	t.Cleanup(srv.Close)
	agent := session(t, srv.URL, agentToken)

	iv, errText := tool(t, agent, "propose", map[string]any{
		"kind": "reset", "subject": map[string]any{"kind": "widget", "id": "w1"}, "reason": "widget is stuck on",
		"evidence": []string{"state on"}, "expect": map[string]string{"state": "on"}, "client_key": "outcome-1",
	})
	if errText != "" {
		t.Fatalf("propose: %s", errText)
	}
	if code, got := httpDo(t, "POST", srv.URL+"/v1/interventions/"+iv["id"].(string)+"/approve", personToken, `{"note":"go"}`); code != 200 || got["status"] != "executed" {
		t.Fatalf("approve = %d %v, want executed", code, got)
	}

	ctx := context.Background()
	outcomes := postgres.NewOutcomeStore(pool)
	if err := built.Outcomes.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := outcomes.List(ctx, outcome.Filter{})
	if err != nil || len(got) != 1 || got[0].Status != outcome.StatusPending || got[0].Goal != "widget is off" {
		t.Fatalf("outcomes right after the reset = %+v, %v; want one pending", got, err)
	}
	clk.Advance(time.Minute)
	if err := built.Outcomes.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	got, err = outcomes.List(ctx, outcome.Filter{})
	if err != nil || len(got) != 1 || got[0].Status != outcome.StatusMet || got[0].SettledAt == nil || !got[0].SettledAt.Equal(*got[0].Deadline) {
		t.Errorf("outcomes a minute later = %+v, %v; want one met, settled at its deadline", got, err)
	}
	if code, listed := httpDoList(t, srv.URL+"/v1/outcomes?status=met", personToken); code != 200 || len(listed) != 1 || listed[0]["intervention_id"] != iv["id"] || listed[0]["goal"] != "widget is off" {
		t.Errorf("GET /v1/outcomes?status=met = %d %v, want the reset's met outcome", code, listed)
	}
	if code, one := httpDo(t, "GET", srv.URL+"/v1/interventions/"+iv["id"].(string)+"/outcome", personToken, ""); code != 200 || one["status"] != "met" {
		t.Errorf("GET the reset's outcome = %d %v, want met", code, one)
	}
}
