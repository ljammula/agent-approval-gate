package delivery

import (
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

func Module(orders Orders, clk gate.Clock) app.Module {
	return app.Module{Actions: []gate.ActionKind{action{orders, UnassignKind}, action{orders, AssignKind}, action{orders, CancelKind}}, Alerts: Alerts(orders, clk), Tools: Tools(orders, clk), Agents: []app.Agent{
		{ID: AgentID, Owns: []string{"late", "stuck", "unassigned"}, Kinds: []gate.Kind{UnassignKind, AssignKind, CancelKind}, Tools: []string{"get_order", "get_order_timeline", "list_courier_candidates", "get_courier_status", "get_store_status"}},
		{ID: BriefAgentID, Owns: []string{BriefKind}, Tools: []string{mcpapi.ListLedgerName, mcpapi.ListOutcomesName}},
	}, Scheduled: map[string]time.Duration{BriefKind: BriefEvery}}
}
