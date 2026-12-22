package support

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
)

const (
	AutoRefundLimitCents           = 5000
	RefundWindow                   = 30 * 24 * time.Hour
	RefundKind           gate.Kind = "refund"
	EscalateKind         gate.Kind = "escalate_to_human"
)

// GoalResolved is the goal of an escalation: the ticket is resolved within ResolveWithin. refund has
// no goal: Refund settles at once and no later state tells whether it worked.
const (
	GoalResolved  = "resolved"
	ResolveWithin = 4 * time.Hour
)

var _ outcome.Watched = action{}

type action struct {
	tickets Tickets
	kind    gate.Kind
	clock   gate.Clock
	inbox   *Inbox // nil: no filing is refused a proposal
}

func (a action) Name() gate.Kind { return a.kind }
func (a action) Check(p gate.Proposal) string {
	if p.Subject.Kind != TicketKind {
		return "action applies to a ticket"
	}
	paid, refunded, why := checkExpect(p.Expect)
	if why != "" {
		return why
	}
	switch a.kind {
	case RefundKind:
		if why := checkRefund(p.Args, paid-refunded); why != "" {
			return why
		}
		return checkPolicyEvidence(p.Evidence)
	case EscalateKind:
		return checkEscalate(p.Args)
	}
	return "unknown action kind"
}

func checkExpect(expect map[string]string) (paid, refunded int, why string) {
	if expect["status"] != "open" {
		return 0, 0, "expect status must be open"
	}
	if len(expect) != 3 {
		return 0, 0, "expect must contain only status, paid_cents, and refunded_cents"
	}
	paid, e1 := strconv.Atoi(expect["paid_cents"])
	refunded, e2 := strconv.Atoi(expect["refunded_cents"])
	if e1 != nil || e2 != nil || paid < 0 || refunded < 0 {
		return 0, 0, "paid_cents and refunded_cents must be non-negative integers"
	}
	return paid, refunded, ""
}

func checkRefund(args map[string]any, balance int) string {
	if len(args) != 2 {
		return "refund requires exactly amount_cents and reason_code"
	}
	amount, ok := integral(args["amount_cents"])
	if !ok || amount < 1 || amount > AutoRefundLimitCents {
		return "amount_cents must be an integer from 1 through the refund ceiling"
	}
	if amount > balance {
		return "amount_cents exceeds the expected balance"
	}
	reason, ok := args["reason_code"].(string)
	if !ok || !refundableClaims[reason] {
		return "reason_code must be damaged_item, not_delivered, or wrong_item"
	}
	return ""
}

// checkPolicyEvidence requires a refund to cite at least one policy section ("policy:RP-nn") and every
// cited section to exist. It cannot know which sections the agent retrieved; that check is the agent's.
func checkPolicyEvidence(evidence []string) string {
	cited := 0
	for _, item := range evidence {
		id, ok := strings.CutPrefix(item, PolicyCitePrefix)
		if !ok {
			continue
		}
		if !HasSection(id) {
			return "evidence cites a policy section that does not exist"
		}
		cited++
	}
	if cited == 0 {
		return "refund requires evidence citing a policy section (policy:RP-nn)"
	}
	return ""
}

func checkEscalate(args map[string]any) string {
	if len(args) != 1 {
		return "escalate_to_human requires exactly queue"
	}
	queue, ok := args["queue"].(string)
	if !ok || (queue != "billing" && queue != "manager") {
		return "queue must be billing or manager"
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
var refundableClaims = map[string]bool{"damaged_item": true, "not_delivered": true, "wrong_item": true}

func (a action) Anchor(ctx context.Context, p gate.Proposal) (gate.Proposal, error) {
	t, err := a.tickets.Get(ctx, p.Subject.ID)
	if err != nil {
		return p, missing(err)
	}
	if proposed, err := a.inbox.Proposed(ctx, t); err != nil {
		return p, err
	} else if proposed {
		return p, gate.Refused("this filing already had its proposal")
	}
	if a.kind != RefundKind {
		return p, nil
	}
	amount, _ := integral(p.Args["amount_cents"])
	if reason, _ := p.Args["reason_code"].(string); reason != t.ClaimCode {
		return p, gate.Refused("reason_code must equal the ticket claim_code")
	}
	if amount != t.RequestedCents {
		return p, gate.Refused("amount_cents must equal the ticket requested_cents")
	}
	o, err := a.tickets.Order(ctx, t.OrderID)
	if err != nil {
		return p, missing(err)
	}
	if o.DeliveredAt.IsZero() {
		return p, gate.Refused("order has no delivery date")
	}
	if a.clock.Now().Sub(o.DeliveredAt) > RefundWindow {
		return p, gate.Refused("order was delivered more than 30 days ago")
	}
	return p, nil
}

// missing is ErrSubjectNotFound for a store's not-found answer; any other error passes through so the gate can retry.
func missing(err error) error {
	if errors.Is(err, ErrNotFound) {
		return gate.ErrSubjectNotFound
	}
	return err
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

// Goal is that an escalated ticket is resolved within ResolveWithin. refund has no goal.
func (a action) Goal(_ context.Context, iv gate.Intervention) (string, time.Time, bool, error) {
	if a.kind != EscalateKind || iv.ExecutedAt == nil {
		return "", time.Time{}, false, nil
	}
	return GoalResolved, iv.ExecutedAt.Add(ResolveWithin), true, nil
}

// Reached says whether the ticket read as resolved.
func (action) Reached(_ gate.Intervention, seen gate.Observed) bool {
	return seen["status"] == "resolved"
}
