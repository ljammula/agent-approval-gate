package delivery

import (
	"time"

	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

const AgentID = "order-exceptions"

func Module(orders Orders, clk gate.Clock) app.Module {
	return app.Module{Actions: []gate.ActionKind{action{orders, UnassignKind}, action{orders, AssignKind}, action{orders, CancelKind}}, Alerts: Alerts(orders, clk), Tools: Tools(orders, clk), Agents: []app.Agent{{ID: AgentID, Owns: []string{"late", "stuck", "unassigned"}, Kinds: []gate.Kind{UnassignKind, AssignKind, CancelKind}, Tools: []string{"get_order", "get_order_timeline", "list_courier_candidates", "get_courier_status", "get_store_status"}}}, Scheduled: map[string]time.Duration{}}
}
