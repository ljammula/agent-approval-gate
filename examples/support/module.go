package support

import (
	"github.com/ljammula/agent-approval-gate/core/api/a2aapi"
	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"time"
)

const AgentID = "ticket-triage"

// DefaultCardURL is where the agent card says POST /a2a is: the dev server's default address. A
// deployment sets Module.Card.URL to its own absolute URL.
const DefaultCardURL = "http://127.0.0.1:8090/a2a"

// Module is the support business. When the store can open tickets (it implements Intake), the
// module also takes requests from outside agents over A2A.
func Module(t Tickets, clk gate.Clock) app.Module {
	m := app.Module{Actions: []gate.ActionKind{action{t, RefundKind, clk}, action{t, EscalateKind, clk}}, Alerts: Alerts(t, clk), Tools: Tools(t, clk), Agents: []app.Agent{{ID: AgentID, Owns: []string{"needs_person", "refund_request"}, Kinds: []gate.Kind{RefundKind, EscalateKind}, Tools: []string{"get_ticket", "get_ticket_order", "list_ticket_refunds", "get_ticket_text", "search_refund_policy"}}}, Scheduled: map[string]time.Duration{}}
	if in, ok := t.(Intake); ok {
		m.Inbox, m.Card = NewInbox(t, in, clk), card()
	}
	return m
}

func card() a2aapi.Card {
	return a2aapi.Card{
		Name:        "Support refund requests",
		Description: "Takes a refund request for a delivered order from a partner's agent: an order id, a claim code and an amount, and optionally a short note. A person decides every refund; the request is never answered with a decision from this agent.",
		Version:     "1",
		URL:         DefaultCardURL,
		Skills: []a2aapi.Skill{{
			ID: "file_refund_request", Name: "File a refund request",
			Description: "Send one data part {order_id, claim_code, amount_cents} and at most one text part. Poll the task: working while it waits for a person, then completed, rejected or failed.",
			Tags:        []string{"refund", "support"},
			Examples:    []string{`{"order_id":"o-5101","claim_code":"damaged_item","amount_cents":1800}`},
		}},
	}
}
