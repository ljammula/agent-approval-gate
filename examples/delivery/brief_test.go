package delivery_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/store/postgres/dbtest"
	delivery "github.com/ljammula/agent-approval-gate/examples/delivery"
)

const (
	orderToken = "abcdefghijklmnopqrstuvwxyz012345"
	briefToken = "ops-brief-token-0123456789abcdefghij"
)

// The brief agent sees the core tools plus list_ledger and list_outcomes and nothing else, claims
// the daily_brief period task with its window in the payload, and cannot propose: it has no kinds,
// so the gate denies and records the denial, which list_ledger then shows.
func TestBriefAgentSurfaceClaimAndNoProposals(t *testing.T) {
	pool := dbtest.NewPool(t)
	s, c := rig()
	tokens, err := auth.ParseDevTokens(strings.NewReader(`{"tokens":[{"token":"` + orderToken + `","id":"order-exceptions","role":"agent"},{"token":"` + briefToken + `","id":"ops-brief","role":"agent"}]}`))
	requireErrFree(t, err)
	h, err := app.Handler(pool, tokens, c, delivery.Module(s, c), tokens)
	requireErrFree(t, err)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	brief := connectMCP(t, srv.URL+"/mcp", briefToken)
	requireTools(t, brief, "claim_task", "finish_task", "list_interventions", "propose", "submit_report", mcpapi.ListLedgerName, mcpapi.ListOutcomesName)

	res, err := brief.CallTool(context.Background(), &mcp.CallToolParams{Name: "claim_task"})
	requireErrFree(t, err)
	var claimed struct {
		Task struct {
			Kind    string `json:"kind"`
			Payload struct {
				PeriodStart string `json:"period_start"`
				PeriodEnd   string `json:"period_end"`
			} `json:"payload"`
		} `json:"task"`
	}
	requireErrFree(t, json.Unmarshal([]byte(mcpText(t, res)), &claimed))
	if claimed.Task.Kind != delivery.BriefKind || claimed.Task.Payload.PeriodStart != "2026-11-25T00:00:00Z" || claimed.Task.Payload.PeriodEnd != "2026-11-26T00:00:00Z" {
		t.Fatalf("claimed %+v, want daily_brief for 2026-11-25", claimed.Task)
	}

	res, err = brief.CallTool(context.Background(), &mcp.CallToolParams{Name: "propose", Arguments: map[string]any{
		"kind": "cancel_order", "subject": map[string]any{"kind": delivery.OrderKind, "id": "o-1001"}, "reason": "brief tries",
		"evidence": []string{"none"}, "client_key": "brief-1",
	}})
	requireErrFree(t, err)
	var proposed struct{ Status string }
	requireErrFree(t, json.Unmarshal([]byte(mcpText(t, res)), &proposed))
	if res.IsError || proposed.Status != "denied" {
		t.Fatalf("propose by the brief agent = %s, want a denied intervention", mcpText(t, res))
	}

	res, err = brief.CallTool(context.Background(), &mcp.CallToolParams{Name: mcpapi.ListLedgerName, Arguments: map[string]any{
		"since": c.now.Add(-time.Hour).Format(time.RFC3339), "until": c.now.Add(time.Hour).Format(time.RFC3339),
	}})
	requireErrFree(t, err)
	var ledger struct {
		Interventions []struct{ Kind, Status string } `json:"interventions"`
		Full          bool                            `json:"full"`
	}
	requireErrFree(t, json.Unmarshal([]byte(mcpText(t, res)), &ledger))
	if len(ledger.Interventions) != 1 || ledger.Interventions[0].Kind != "cancel_order" || ledger.Interventions[0].Status != "denied" || ledger.Full {
		t.Fatalf("ledger = %+v, want one denied cancel_order", ledger)
	}

	// The order agent does not see the brief's tools.
	orders := connectMCP(t, srv.URL+"/mcp", orderToken)
	listed, err := orders.ListTools(context.Background(), nil)
	requireErrFree(t, err)
	for _, tool := range listed.Tools {
		if tool.Name == mcpapi.ListLedgerName || tool.Name == mcpapi.ListOutcomesName {
			t.Errorf("order agent sees %s", tool.Name)
		}
	}
}

func TestCheckBriefEveryRefusesWhatListLedgerCannotRead(t *testing.T) {
	for _, c := range []struct {
		d    time.Duration
		want string
	}{
		{delivery.BriefEvery, ""}, {time.Minute, ""}, {48 * time.Hour, ""},
		{0, "positive"}, {-time.Hour, "positive"}, {48*time.Hour + time.Second, "longer than"},
	} {
		err := delivery.CheckBriefEvery(c.d)
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("CheckBriefEvery(%s) = %v, want %q", c.d, err, c.want)
		}
	}
}
