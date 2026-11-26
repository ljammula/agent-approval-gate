package support

import (
	"context"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"strconv"
	"time"
)

const (
	AutoRefundLimitCents           = 5000
	MaxRefundCents                 = 20000
	RefundWindow                   = 30 * 24 * time.Hour
	RefundKind           gate.Kind = "refund"
	EscalateKind         gate.Kind = "escalate_to_human"
)

type action struct {
	tickets Tickets
	kind    gate.Kind
}

func (a action) Name() gate.Kind { return a.kind }
func (a action) Check(p gate.Proposal) string {
	if p.Subject.Kind != TicketKind {
		return "action applies to a ticket"
	}
	if p.Expect["status"] != "open" {
		return "expect status must be open"
	}
	if len(p.Expect) != 3 {
		return "expect must contain only status, paid_cents, and refunded_cents"
	}
	paid, e1 := strconv.Atoi(p.Expect["paid_cents"])
	refunded, e2 := strconv.Atoi(p.Expect["refunded_cents"])
	if e1 != nil || e2 != nil || paid < 0 || refunded < 0 {
		return "paid_cents and refunded_cents must be non-negative integers"
	}
	switch a.kind {
	case RefundKind:
		if len(p.Args) != 2 {
			return "refund requires exactly amount_cents and reason_code"
		}
		amount, ok := integral(p.Args["amount_cents"])
		if !ok || amount < 1 || amount > MaxRefundCents {
			return "amount_cents must be an integer from 1 through the refund ceiling"
		}
		if amount > paid-refunded {
			return "amount_cents exceeds the expected balance"
		}
		reason, ok := p.Args["reason_code"].(string)
		if !ok || !claimCodes[reason] {
			return "reason_code must be a claim code"
		}
	case EscalateKind:
		if len(p.Args) != 1 {
			return "escalate_to_human requires exactly queue"
		}
		queue, ok := p.Args["queue"].(string)
		if !ok || (queue != "billing" && queue != "manager") {
			return "queue must be billing or manager"
		}
	default:
		return "unknown action kind"
	}
	return ""
}
func integral(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case float64:
		if n == float64(int(n)) {
			return int(n), true
		}
	}
	return 0, false
}

var claimCodes = map[string]bool{"damaged_item": true, "not_delivered": true, "wrong_item": true, "changed_mind": true, "other": true}

func (a action) Anchor(ctx context.Context, p gate.Proposal) (gate.Proposal, error) {
	if _, err := a.tickets.Get(ctx, p.Subject.ID); err != nil {
		return p, gate.ErrSubjectNotFound
	}
	return p, nil
}
func (a action) Current(ctx context.Context, p gate.Proposal) (gate.Observed, error) {
	t, err := a.tickets.Get(ctx, p.Subject.ID)
	if err != nil {
		return nil, gate.ErrSubjectNotFound
	}
	o, err := a.tickets.Order(ctx, t.OrderID)
	if err != nil {
		return nil, gate.ErrSubjectNotFound
	}
	rs, err := a.tickets.Refunds(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	total := 0
	for _, r := range rs {
		total += r.AmountCents
	}
	return gate.Observed{"status": t.Status, "paid_cents": strconv.Itoa(o.PaidCents), "refunded_cents": strconv.Itoa(total)}, nil
}
func (a action) Execute(ctx context.Context, iv gate.Intervention, seen gate.Observed, decider string) error {
	var ok bool
	switch a.kind {
	case RefundKind:
		amount, _ := integral(iv.Args["amount_cents"])
		reason, _ := iv.Args["reason_code"].(string)
		refunded, _ := strconv.Atoi(seen["refunded_cents"])
		ok = a.tickets.Refund(ctx, iv.Subject.ID, seen["status"], refunded, amount, reason, iv.ID.String(), decider)
	case EscalateKind:
		queue, _ := iv.Args["queue"].(string)
		ok = a.tickets.Handoff(ctx, iv.Subject.ID, seen["status"], queue, decider)
	}
	if !ok {
		return gate.Refused("status or refunded_cents changed before execution")
	}
	return nil
}
