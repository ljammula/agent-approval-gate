package delivery

import (
	"context"
	"fmt"
	"maps"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
)

const (
	OrderKind              = "order"
	UnassignKind gate.Kind = "unassign_courier"
	AssignKind   gate.Kind = "assign_courier"
	CancelKind   gate.Kind = "cancel_order"
)

// The goals of the kinds that have one, and when each is checked. cancel_order has none: nothing
// is expected to follow a cancellation.
const (
	GoalReassigned = "reassigned"
	GoalDelivered  = "delivered"
	// ReassignWithin is how long after an unassignment the order must have a courier again.
	ReassignWithin = 10 * time.Minute
	// DeliverLateWithin is the deadline of an assignment whose order is already past its promised time.
	DeliverLateWithin = 45 * time.Minute
)

var _ outcome.Watched = action{}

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

// Goal is the goal of an executed action: an unassigned order has a courier again within
// ReassignWithin, and an assigned order is delivered by its promised time (DeliverLateWithin after
// the action when that time had already passed). cancel_order has no goal.
func (a action) Goal(ctx context.Context, iv gate.Intervention) (string, time.Time, bool, error) {
	if iv.ExecutedAt == nil {
		return "", time.Time{}, false, nil
	}
	ran := *iv.ExecutedAt
	switch a.kind {
	case UnassignKind:
		return GoalReassigned, ran.Add(ReassignWithin), true, nil
	case AssignKind:
		o, err := a.orders.Get(ctx, iv.Subject.ID)
		if err != nil {
			// As Current does: a failed read of the order means the order is gone.
			return "", time.Time{}, false, gate.ErrSubjectNotFound
		}
		deadline := o.PromisedBy
		if !deadline.After(ran) {
			deadline = ran.Add(DeliverLateWithin)
		}
		return GoalDelivered, deadline, true, nil
	}
	return "", time.Time{}, false, nil
}

// Reached says whether the order read as the goal wants: a courier again (assigned, picked up or
// delivered) after an unassignment, delivered after an assignment. The goal is a point-in-time
// check at the deadline: an order reassigned and then cancelled before it reads as missed.
func (a action) Reached(_ gate.Intervention, seen gate.Observed) bool {
	switch a.kind {
	case UnassignKind:
		s := seen["status"]
		return s == "assigned" || s == "picked_up" || s == "delivered"
	case AssignKind:
		return seen["status"] == "delivered"
	}
	return false
}
