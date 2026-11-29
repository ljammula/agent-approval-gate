package delivery

import (
	"fmt"
	"time"

	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

const AgentID = "order-exceptions"

// BriefAgentID is the agent that writes the daily brief. It has no action kinds, so the gate denies
// every proposal it makes; it reads the ledger and the outcomes and submits a report.
const BriefAgentID = "ops-brief"

// BriefKind is the scheduled kind the brief agent owns; BriefEvery is its default period.
const (
	BriefKind  = "daily_brief"
	BriefEvery = 24 * time.Hour
)

// CheckBriefEvery says why d cannot be the brief period: it must be positive and, because the brief
// reads one period through list_ledger, at most mcpapi.MaxLedgerWindow.
func CheckBriefEvery(d time.Duration) error {
	switch {
	case d <= 0:
		return fmt.Errorf("-brief-every must be positive, got %s", d)
	case d > mcpapi.MaxLedgerWindow:
		return fmt.Errorf("-brief-every %s is longer than the %s window list_ledger answers for", d, mcpapi.MaxLedgerWindow)
	}
	return nil
}

// Module is the delivery application. Its token file must list the agents "order-exceptions" and
// "ops-brief" as agent principals, or app.Build refuses it (examples/delivery/tokens.dev.json does).
func Module(orders Orders, clk gate.Clock) app.Module {
	return app.Module{Actions: []gate.ActionKind{action{orders, UnassignKind}, action{orders, AssignKind}, action{orders, CancelKind}}, Alerts: Alerts(orders, clk), Tools: Tools(orders, clk), Agents: []app.Agent{
		{ID: AgentID, Owns: []string{"late", "stuck", "unassigned"}, Kinds: []gate.Kind{UnassignKind, AssignKind, CancelKind}, Tools: []string{"get_order", "get_order_timeline", "list_courier_candidates", "get_courier_status", "get_store_status"}},
		{ID: BriefAgentID, Owns: []string{BriefKind}, Tools: []string{mcpapi.ListLedgerName, mcpapi.ListOutcomesName}},
	}, Scheduled: map[string]time.Duration{BriefKind: BriefEvery}}
}
