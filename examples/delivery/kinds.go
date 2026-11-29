package delivery

import (
	"context"
	"fmt"
	"maps"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

const (
	OrderKind              = "order"
	UnassignKind gate.Kind = "unassign_courier"
	AssignKind   gate.Kind = "assign_courier"
	CancelKind   gate.Kind = "cancel_order"
)

type action struct {
	orders Orders
	kind   gate.Kind
}

func (a action) Name() gate.Kind { return a.kind }
func (a action) Check(p gate.Proposal) string {
	if p.Subject.Kind != OrderKind {
		return "action applies to an order"
	}
	if _, ok := p.Expect["status"]; !ok {
		return "expect must include status"
	}
	if _, ok := p.Expect["courier_id"]; !ok {
		return "expect must include courier_id"
	}
	if len(p.Expect) != 2 {
		return "expect must contain only status and courier_id"
	}
	switch a.kind {
	case UnassignKind:
		if p.Expect["status"] != "assigned" || p.Expect["courier_id"] == "" {
			return "unassign requires an assigned order and courier"
		}
		if len(p.Args) != 0 {
			return "unassign takes no arguments"
		}
	case AssignKind:
		if p.Expect["status"] != "ready" || p.Expect["courier_id"] != "" {
			return "assign requires a ready order without a courier"
		}
		if len(p.Args) != 1 {
			return "assign requires exactly courier_id"
		}
		if _, ok := p.Args["courier_id"].(string); !ok {
			return "courier_id must be a string"
		}
	case CancelKind:
		if p.Expect["status"] != "ready" && p.Expect["status"] != "assigned" {
			return "cancel requires a ready or assigned order"
		}
		if len(p.Args) != 0 {
			return "cancel takes no arguments"
		}
	default:
		return "unknown action kind"
	}
	return ""
}
func (a action) Anchor(ctx context.Context, p gate.Proposal) (gate.Proposal, error) {
	if _, err := a.orders.Get(ctx, p.Subject.ID); err != nil {
		return p, gate.ErrSubjectNotFound
	}
	if a.kind == AssignKind {
		id := p.Args["courier_id"].(string)
		found, err := courierExists(ctx, a.orders, p.Subject.ID, id)
		if err != nil {
			return p, err
		}
		if !found {
			return p, fmt.Errorf("%w: courier %q", gate.ErrSubjectNotFound, id)
		}
	}
	p.Args = maps.Clone(p.Args)
	return p, nil
}
func courierExists(ctx context.Context, o Orders, orderID, id string) (bool, error) {
	cs, err := o.Candidates(ctx, orderID)
	if err != nil {
		return false, err
	}
	for _, c := range cs {
		if c.CourierID == id {
			return true, nil
		}
	}
	return false, nil
}
func (a action) Current(ctx context.Context, p gate.Proposal) (gate.Observed, error) {
	o, err := a.orders.Get(ctx, p.Subject.ID)
	if err != nil {
		return nil, gate.ErrSubjectNotFound
	}
	return gate.Observed{"status": o.Status, "courier_id": o.CourierID}, nil
}
func (a action) Execute(ctx context.Context, iv gate.Intervention, seen gate.Observed, _ string) error {
	var ok bool
	switch a.kind {
	case UnassignKind:
		ok = a.orders.Unassign(ctx, iv.Subject.ID, seen["status"], seen["courier_id"])
	case AssignKind:
		id, _ := iv.Args["courier_id"].(string)
		found, err := courierExists(ctx, a.orders, iv.Subject.ID, id)
		if err != nil {
			return err
		}
		if !found {
			return gate.Refused("courier no longer available")
		}
		ok = a.orders.Assign(ctx, iv.Subject.ID, seen["status"], seen["courier_id"], id)
	case CancelKind:
		ok = a.orders.Cancel(ctx, iv.Subject.ID, seen["status"], seen["courier_id"])
	}
	if !ok {
		return gate.Refused("status or courier_id changed before execution")
	}
	return nil
}
