package support_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
	"github.com/ljammula/agent-approval-gate/core/outcome"
	"github.com/ljammula/agent-approval-gate/core/outcome/memstore"
	"github.com/ljammula/agent-approval-gate/examples/support"
	"github.com/ljammula/agent-approval-gate/examples/support/sim"
)

// outcomeRig is the support module's kinds, a simulator and a sweep over memory stores.
type outcomeRig struct {
	t     *testing.T
	sim   *sim.Simulator
	clock *fixedClock
	gate  *gatetest.MemStore
	store *memstore.Store
	svc   *outcome.Service
}

func newOutcomeRig(t *testing.T) *outcomeRig {
	t.Helper()
	s, c := rig()
	g := gatetest.NewMemStore()
	st := memstore.New(g)
	return &outcomeRig{t: t, sim: s, clock: c, gate: g, store: st, svc: outcome.New(g, st, c, support.Module(s, c).Actions)}
}

// executed stores an intervention of kind about ticket t-2001 that ran now.
func (r *outcomeRig) executed(kind gate.Kind) gate.Intervention {
	r.t.Helper()
	at := r.clock.now
	iv := gate.Intervention{
		ID: uuid.New(), Kind: kind, Subject: gate.Subject{Kind: support.TicketKind, ID: "t-2001"}, Reason: "r",
		Evidence: []string{"e"}, Expect: map[string]string{"status": "open"}, Status: gate.StatusExecuted,
		ProposedBy: support.AgentID, ClientKey: uuid.NewString(), CreatedAt: at.Add(-time.Minute), ExpiresAt: at.Add(time.Hour),
		DecidedBy: "support-1", DecidedAt: &at, ExecutedAt: &at,
	}
	if err := r.gate.Create(context.Background(), iv); err != nil {
		r.t.Fatal(err)
	}
	return iv
}

func (r *outcomeRig) sweepAfter(d time.Duration) outcome.Outcome {
	r.t.Helper()
	r.clock.now = r.clock.now.Add(d)
	if err := r.svc.Sweep(context.Background()); err != nil {
		r.t.Fatal(err)
	}
	all, err := r.store.List(context.Background(), outcome.Filter{})
	if err != nil || len(all) != 1 {
		r.t.Fatalf("outcomes = %d, %v; want 1", len(all), err)
	}
	return all[0]
}

func TestEscalationIsMetWhenTheTicketIsResolvedWithinFourHours(t *testing.T) {
	r := newOutcomeRig(t)
	iv := r.executed(support.EscalateKind)
	if o := r.sweepAfter(0); o.Status != outcome.StatusPending || o.Goal != support.GoalResolved || !o.Deadline.Equal(iv.ExecutedAt.Add(4*time.Hour)) {
		t.Fatalf("right after the escalation: %+v, want pending, goal resolved, due in 4 h", o)
	}
	if !r.sim.Handoff(context.Background(), "t-2001", "open", "billing", "support-1") || !r.sim.Resolve("t-2001") {
		t.Fatal("the ticket did not go to a human and come back resolved")
	}
	if o := r.sweepAfter(support.ResolveWithin); o.Status != outcome.StatusMet {
		t.Errorf("at the deadline: %+v, want met", o)
	}
}

func TestEscalationIsMissedWhenTheTicketIsStillWithAHuman(t *testing.T) {
	r := newOutcomeRig(t)
	r.executed(support.EscalateKind)
	r.sweepAfter(0)
	r.sim.Handoff(context.Background(), "t-2001", "open", "billing", "support-1")
	if o := r.sweepAfter(support.ResolveWithin - time.Second); o.Status != outcome.StatusPending {
		t.Fatalf("a second before the deadline: %+v, want pending", o)
	}
	if o := r.sweepAfter(time.Second); o.Status != outcome.StatusMissed {
		t.Errorf("at the deadline: %+v, want missed", o)
	}
}

func TestRefundHasNoGoal(t *testing.T) {
	r := newOutcomeRig(t)
	r.executed(support.RefundKind)
	if o := r.sweepAfter(0); o.Status != outcome.StatusNoGoal || o.Deadline != nil {
		t.Errorf("refund outcome = %+v, want no_goal with no deadline", o)
	}
}

func TestResolveTakesOnlyATicketThatIsWithAHuman(t *testing.T) {
	s, _ := rig()
	if !s.Resolve("t-2003") {
		t.Error("Resolve of a ticket with a human = false, want true")
	}
	if s.Resolve("t-2003") {
		t.Error("Resolve of an already resolved ticket = true, want false")
	}
	if s.Resolve("t-2001") || s.Resolve("nope") {
		t.Error("Resolve of an open or unknown ticket = true, want false")
	}
}
