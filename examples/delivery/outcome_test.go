package delivery_test

import (
	"context"
	"flag"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
	"github.com/ljammula/agent-approval-gate/core/outcome"
	"github.com/ljammula/agent-approval-gate/core/outcome/memstore"
	delivery "github.com/ljammula/agent-approval-gate/examples/delivery"
	"github.com/ljammula/agent-approval-gate/examples/delivery/sim"
	"github.com/ljammula/agent-approval-gate/internal/walkrecord"
)

// update rewrites the goal_monitoring unit's recorded traces from this run.
var update = flag.Bool("update", false, "rewrite the traces of docs/learn/units/goal_monitoring.json")

const unitPath = "../../docs/learn/units/goal_monitoring.json"

var (
	agent  = gate.Principal{ID: delivery.AgentID, Role: gate.RoleAgent}
	person = gate.Principal{ID: "ops-1", Role: gate.RolePerson}
)

// outcomeRig is the delivery kinds, a simulator, the gate and the sweep over memory stores, on a
// clock that starts at the simulator's seed time.
type outcomeRig struct {
	t      *testing.T
	sim    *sim.Simulator
	clock  *fixedClock
	start  time.Time
	gate   *gate.Gate
	gs     *gatetest.MemStore
	store  *memstore.Store
	svc    *outcome.Service
	module []gate.ActionKind
}

func newOutcomeRig(t *testing.T) *outcomeRig {
	t.Helper()
	s, c := rig()
	mod := delivery.Module(s, c)
	gs := gatetest.NewMemStore()
	g, err := gate.New(gs, c, gate.Config{Actions: mod.Actions, Principals: map[string]gate.Allow{delivery.AgentID: {Actions: mod.Agents[0].Kinds}}})
	requireErrFree(t, err)
	st := memstore.New(gs)
	return &outcomeRig{t: t, sim: s, clock: c, start: c.now, gate: g, gs: gs, store: st, svc: outcome.New(gs, st, c, mod.Actions), module: mod.Actions}
}

// run proposes a kind on an order and has a person approve it, so that it executes now.
func (r *outcomeRig) run(kind gate.Kind, orderID string, expect map[string]string, args map[string]any) gate.Intervention {
	r.t.Helper()
	ctx := context.Background()
	iv, err := r.gate.Propose(ctx, agent, gate.Proposal{
		Kind: kind, Subject: gate.Subject{Kind: delivery.OrderKind, ID: orderID}, Reason: "test", Evidence: []string{"read with get_order"},
		Expect: expect, Args: args, ClientKey: string(kind) + orderID,
	})
	requireErrFree(r.t, err)
	iv, err = r.gate.Approve(ctx, iv.ID, person, "go")
	requireErrFree(r.t, err)
	if iv.Status != gate.StatusExecuted {
		r.t.Fatalf("%s on %s ended %s (%s), want executed", kind, orderID, iv.Status, iv.Outcome)
	}
	return iv
}

func (r *outcomeRig) unassign() gate.Intervention {
	return r.run(delivery.UnassignKind, "o-1001", map[string]string{"status": "assigned", "courier_id": "c-17"}, nil)
}

// sweepAt moves the clock to d after the start and sweeps once.
func (r *outcomeRig) sweepAt(d time.Duration) {
	r.t.Helper()
	r.clock.now = r.start.Add(d)
	requireErrFree(r.t, r.svc.Sweep(context.Background()))
}

func (r *outcomeRig) only() outcome.Outcome {
	r.t.Helper()
	all, err := r.store.List(context.Background(), outcome.Filter{})
	if err != nil || len(all) != 1 {
		r.t.Fatalf("outcomes = %d, %v; want 1", len(all), err)
	}
	return all[0]
}

func TestUnassignIsMetWhenTheOrderHasACourierAgainWithinTenMinutes(t *testing.T) {
	r := newOutcomeRig(t)
	r.unassign()
	r.sweepAt(0)
	if o := r.only(); o.Status != outcome.StatusPending || o.Goal != delivery.GoalReassigned || !o.Deadline.Equal(r.start.Add(delivery.ReassignWithin)) {
		t.Fatalf("right after the unassignment: %+v, want pending, goal reassigned, due in 10 minutes", o)
	}
	if !r.sim.Assign(context.Background(), "o-1001", "ready", "", "c-21") {
		t.Fatal("the order was not reassigned")
	}
	r.sweepAt(delivery.ReassignWithin)
	if o := r.only(); o.Status != outcome.StatusMet {
		t.Errorf("at the deadline: %+v, want met", o)
	}
}

func TestUnassignIsMissedWhenTheOrderStillHasNoCourier(t *testing.T) {
	r := newOutcomeRig(t)
	r.unassign()
	r.sweepAt(0)
	r.sweepAt(delivery.ReassignWithin - time.Second)
	if o := r.only(); o.Status != outcome.StatusPending {
		t.Fatalf("a second before the deadline: %+v, want pending", o)
	}
	r.sweepAt(delivery.ReassignWithin)
	if o := r.only(); o.Status != outcome.StatusMissed {
		t.Errorf("at the deadline: %+v, want missed", o)
	}
}

func TestCancelHasNoGoal(t *testing.T) {
	r := newOutcomeRig(t)
	r.run(delivery.CancelKind, "o-1001", map[string]string{"status": "assigned", "courier_id": "c-17"}, nil)
	r.sweepAt(0)
	if o := r.only(); o.Status != outcome.StatusNoGoal || o.Deadline != nil {
		t.Errorf("cancel outcome = %+v, want no_goal with no deadline", o)
	}
}

func TestAssignIsDueAtThePromisedTimeOrFortyFiveMinutesAfterWhenThatPassed(t *testing.T) {
	r := newOutcomeRig(t)
	assign := r.module[1].(outcome.Watched)
	order, err := r.sim.Get(context.Background(), "o-1003")
	requireErrFree(t, err)
	cases := []struct {
		name string
		ran  time.Time
		want time.Time
	}{
		{"before the promised time", order.PromisedBy.Add(-10 * time.Minute), order.PromisedBy},
		{"after the promised time", order.PromisedBy.Add(30 * time.Minute), order.PromisedBy.Add(30*time.Minute + delivery.DeliverLateWithin)},
		{"at the promised time", order.PromisedBy, order.PromisedBy.Add(delivery.DeliverLateWithin)},
	}
	for _, c := range cases {
		iv := gate.Intervention{Kind: delivery.AssignKind, Subject: gate.Subject{Kind: delivery.OrderKind, ID: "o-1003"}, ExecutedAt: &c.ran}
		name, deadline, ok, err := assign.Goal(context.Background(), iv)
		if err != nil || !ok || name != delivery.GoalDelivered || !deadline.Equal(c.want) {
			t.Errorf("%s: Goal = %q, %v, %v, %v; want delivered due %v", c.name, name, deadline, ok, err, c.want)
		}
	}
	missing := gate.Intervention{Kind: delivery.AssignKind, Subject: gate.Subject{Kind: delivery.OrderKind, ID: "nope"}, ExecutedAt: &order.PromisedBy}
	if _, _, ok, err := assign.Goal(context.Background(), missing); err == nil || ok {
		t.Errorf("Goal of an order the store lacks = ok %v, %v; want an error so the sweep retries", ok, err)
	}
}

func TestAssignOfAnOrderThatIsGoneIsRecordedAsSubjectGone(t *testing.T) {
	r := newOutcomeRig(t)
	at := r.clock.now
	iv := gate.Intervention{
		ID: uuid.New(), Kind: delivery.AssignKind, Subject: gate.Subject{Kind: delivery.OrderKind, ID: "o-gone"}, Reason: "r",
		Evidence: []string{"e"}, Expect: map[string]string{"status": "ready", "courier_id": ""}, Args: map[string]any{"courier_id": "c-21"},
		Status: gate.StatusExecuted, ProposedBy: delivery.AgentID, ClientKey: "gone", CreatedAt: at.Add(-time.Minute),
		ExpiresAt: at.Add(time.Hour), DecidedBy: "ops-1", DecidedAt: &at, ExecutedAt: &at,
	}
	requireErrFree(t, r.gs.Create(context.Background(), iv))
	r.sweepAt(0)
	if o := r.only(); o.Status != outcome.StatusUnknown || o.Reason != outcome.ReasonSubjectGone {
		t.Errorf("outcome = %+v, want unknown/subject_gone", o)
	}
}

func TestReachedReadsTheStatusTheGoalWants(t *testing.T) {
	unassign, assign, cancel := watched(t, delivery.UnassignKind), watched(t, delivery.AssignKind), watched(t, delivery.CancelKind)
	for status, want := range map[string][2]bool{
		"ready": {false, false}, "assigned": {true, false}, "picked_up": {true, false}, "delivered": {true, true}, "cancelled": {false, false},
	} {
		seen := gate.Observed{"status": status, "courier_id": "c-1"}
		if got := unassign.Reached(gate.Intervention{}, seen); got != want[0] {
			t.Errorf("unassign Reached(%s) = %v, want %v", status, got, want[0])
		}
		if got := assign.Reached(gate.Intervention{}, seen); got != want[1] {
			t.Errorf("assign Reached(%s) = %v, want %v", status, got, want[1])
		}
		if cancel.Reached(gate.Intervention{}, seen) {
			t.Errorf("cancel Reached(%s) = true, want false", status)
		}
	}
}

func watched(t *testing.T, kind gate.Kind) outcome.Watched {
	t.Helper()
	s, c := rig()
	for _, a := range delivery.Module(s, c).Actions {
		if a.Name() == kind {
			return a.(outcome.Watched)
		}
	}
	t.Fatalf("kind %s is not in the module", kind)
	return nil
}

// orderLine says where order o-1001 stands now, as the sweep's read would see it.
func orderLine(r *outcomeRig) string {
	o, err := r.sim.Get(context.Background(), "o-1001")
	requireErrFree(r.t, err)
	courier := o.CourierID
	if courier == "" {
		courier = "none"
	}
	return fmt.Sprintf("status %s, courier %s", o.Status, courier)
}

// since is how long after the action the clock stands.
func since(r *outcomeRig) string { return "+" + r.clock.now.Sub(r.start).String() }

// walkWithout runs a kind with no goal: executed is the last fact.
func walkWithout(t *testing.T) walkrecord.Trace {
	r, rec := newOutcomeRig(t), &walkrecord.Recorder{}
	iv := r.run(delivery.CancelKind, "o-1001", map[string]string{"status": "assigned", "courier_id": "c-17"}, nil)
	rec.Add("gate", "execute", "", "approve cancel_order on o-1001", fmt.Sprintf("%s; o-1001: %s", iv.Status, orderLine(r)))
	r.sweepAt(0)
	o := r.only()
	rec.Add("code", "sweep", "", "sweep "+since(r), fmt.Sprintf("%s: no deadline, nothing to read", o.Status))
	return rec.Trace("executed is the last fact: nothing records whether the cancellation did what it was for")
}

// walkWith runs a kind with a goal, past its deadline, with no courier assigned in between.
func walkWith(t *testing.T) walkrecord.Trace {
	r, rec := newOutcomeRig(t), &walkrecord.Recorder{}
	iv := r.unassign()
	rec.Add("gate", "execute", "", "approve unassign_courier on o-1001", fmt.Sprintf("%s; o-1001: %s", iv.Status, orderLine(r)))
	r.sweepAt(0)
	o := r.only()
	rec.Add("code", "set goal", "[1 set goal and deadline]", "sweep "+since(r),
		fmt.Sprintf("goal %s, deadline +%s, %s", o.Goal, o.Deadline.Sub(r.start), o.Status))
	r.sweepAt(delivery.ReassignWithin - time.Second)
	rec.Add("code", "wait", "", "sweep "+since(r), "still "+string(r.only().Status))
	r.sweepAt(delivery.ReassignWithin)
	rec.Add("tool", "read order", "[2 read order]", "sweep "+since(r)+": current state of o-1001", orderLine(r))
	o = r.only()
	rec.Add("code", "record", "[3 record met | missed]", "goal reassigned against that state",
		fmt.Sprintf("%s, settled at the deadline: %t", o.Status, o.SettledAt != nil && o.SettledAt.Equal(*o.Deadline)))
	return rec.Trace("missed: the order had no courier at the deadline, and the outcome says so")
}

// TestOutcomeWalk records the goal_monitoring unit's two traces and fails when the unit's
// committed ones are stale; -update rewrites them.
func TestOutcomeWalk(t *testing.T) {
	walkrecord.Check(t, unitPath, walkrecord.Traces{Without: walkWithout(t), With: walkWith(t)}, *update,
		"go test ./examples/delivery -run TestOutcomeWalk -update")
}
