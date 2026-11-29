package support

import (
	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"time"
)

const AgentID = "ticket-triage"

func Module(t Tickets, clk gate.Clock) app.Module {
	return app.Module{Actions: []gate.ActionKind{action{t, RefundKind, clk}, action{t, EscalateKind, clk}}, Alerts: Alerts(t, clk), Tools: Tools(t, clk), Agents: []app.Agent{{ID: AgentID, Owns: []string{"needs_person", "refund_request"}, Kinds: []gate.Kind{RefundKind, EscalateKind}, Tools: []string{"get_ticket", "get_ticket_order", "list_ticket_refunds", "get_ticket_text", "search_refund_policy"}}}, Scheduled: map[string]time.Duration{}}
}
