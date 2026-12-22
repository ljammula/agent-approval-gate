package support

import (
	"context"
	"encoding/json"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/router"
	"time"
)

type alertSource struct {
	tickets Tickets
	clock   gate.Clock
	inbox   *Inbox // nil: every open ticket is offered
}

func Alerts(t Tickets, clk gate.Clock) router.Alerts { return alertSource{t, clk, nil} }
func (a alertSource) Open(ctx context.Context) ([]router.AlertRef, error) {
	ts, err := a.tickets.Open(ctx)
	if err != nil {
		return nil, err
	}
	now := a.clock.Now()
	out := []router.AlertRef{}
	for _, t := range ts {
		if t.Status != "open" {
			continue
		}
		proposed, err := a.inbox.Proposed(ctx, t)
		if err != nil {
			return nil, err
		}
		if proposed {
			continue // a filing gets one proposal
		}
		kind, priority := "refund_request", 5
		if t.Category != "refund" {
			kind, priority = "needs_person", 7
		}
		if t.FiledBy != "" {
			priority = FiledPriority
		}
		payload := map[string]any{"category": category(t.Category), "minutes_open": int(now.Sub(t.OpenedAt) / time.Minute)}
		if kind == "refund_request" {
			payload["requested_cents"] = t.RequestedCents
		}
		raw, _ := json.Marshal(payload)
		out = append(out, router.AlertRef{Kind: kind, Subject: gate.Subject{Kind: TicketKind, ID: t.ID}, Payload: raw, Priority: priority, OpenedAt: t.OpenedAt})
	}
	return out, nil
}
func category(v string) string {
	if v == "refund" || v == "speak_to_person" || v == "other" {
		return v
	}
	return "other"
}
