package support

import (
	"net"

	"github.com/ljammula/agent-approval-gate/core/api/a2aapi"
	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"time"
)

const AgentID = "ticket-triage"

// DefaultAddr is the listen address core/app's -addr and AAG_ADDR default to.
const DefaultAddr = "127.0.0.1:8090"

// CardURL is the absolute URL of POST /a2a for a server listening on addr. A wildcard or empty host
// becomes the loopback address, since the card needs a host a client can dial.
func CardURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return CardURL(DefaultAddr)
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/a2a"
}

// CardURLFromEnv is the card's URL for a deployment: AAG_A2A_URL when set (a host port a container
// maps, or a public name), else derived from AAG_ADDR, else from the default address.
func CardURLFromEnv(env func(string) string) string {
	if u := env("AAG_A2A_URL"); u != "" {
		return u
	}
	if addr := env("AAG_ADDR"); addr != "" {
		return CardURL(addr)
	}
	return CardURL(DefaultAddr)
}

// Module is the support business. When the store can open tickets (it implements Intake), the
// module also takes requests from outside agents over A2A.
func Module(t Tickets, clk gate.Clock) app.Module {
	var inbox *Inbox
	if in, ok := t.(Intake); ok {
		inbox = NewInbox(t, in, clk)
	}
	m := app.Module{Actions: []gate.ActionKind{action{t, RefundKind, clk, inbox}, action{t, EscalateKind, clk, inbox}}, Alerts: alertSource{t, clk, inbox}, Tools: Tools(t, clk), Agents: []app.Agent{{ID: AgentID, Owns: []string{"needs_person", "refund_request"}, Kinds: []gate.Kind{RefundKind, EscalateKind}, Tools: []string{"get_ticket", "get_ticket_order", "list_ticket_refunds", "get_ticket_text", "search_refund_policy"}}}, Scheduled: map[string]time.Duration{}}
	if inbox != nil {
		m.Inbox, m.Card = inbox, card()
	}
	return m
}

func card() a2aapi.Card {
	return a2aapi.Card{
		Name:        "Support refund requests",
		Description: "Takes a refund request for a delivered order from a partner's agent: an order id, a claim code and an amount, and optionally a short note. A person decides every refund; the request is never answered with a decision from this agent.",
		Version:     "1",
		URL:         CardURL(DefaultAddr),
		Skills: []a2aapi.Skill{{
			ID: "file_refund_request", Name: "File a refund request",
			Description: "Send one data part {order_id, claim_code, amount_cents} and at most one text part. Poll the task: working while it waits for a person, then completed, rejected or failed.",
			Tags:        []string{"refund", "support"},
			Examples:    []string{`{"order_id":"o-5101","claim_code":"damaged_item","amount_cents":1800}`},
		}},
	}
}
