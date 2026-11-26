package delivery

import (
	"context"
	"encoding/json"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/router"
)

type alertSource struct {
	orders Orders
	clock  gate.Clock
}

func Alerts(orders Orders, clk gate.Clock) router.Alerts { return alertSource{orders, clk} }
func (a alertSource) Open(ctx context.Context) ([]router.AlertRef, error) {
	orders, err := a.orders.Active(ctx)
	if err != nil {
		return nil, err
	}
	now := a.clock.Now()
	out := []router.AlertRef{}
	for _, o := range orders {
		kind, priority, opened, limit := "", 0, time.Time{}, 0
		minutes := int(now.Sub(o.StatusSince) / time.Minute)
		switch {
		case now.After(o.PromisedBy):
			kind, priority, opened, limit = "late", 8, o.PromisedBy, 0
			minutes = int(now.Sub(o.PromisedBy) / time.Minute)
		case o.Status == "assigned" && now.Sub(o.StatusSince) > 15*time.Minute:
			kind, priority, opened, limit = "stuck", 6, o.StatusSince, 15
		case o.Status == "ready" && now.Sub(o.StatusSince) > 10*time.Minute:
			kind, priority, opened, limit = "unassigned", 4, o.StatusSince, 10
		}
		if kind == "" {
			continue
		}
		payload, _ := json.Marshal(map[string]any{"status": o.Status, "minutes": minutes, "limit_minutes": limit})
		out = append(out, router.AlertRef{Kind: kind, Subject: gate.Subject{Kind: OrderKind, ID: o.ID}, Payload: payload, Priority: priority, OpenedAt: opened})
	}
	return out, nil
}
