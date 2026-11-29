package outcome_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
	"github.com/ljammula/agent-approval-gate/core/outcome"
	"github.com/ljammula/agent-approval-gate/core/outcome/outcometest"
)

type rig struct {
	t     *testing.T
	gate  *gatetest.MemStore
	store *outcometest.MemStore
	clock *gatetest.FixedClock
	kind  *outcometest.Kind
	svc   *outcome.Service
}

// newRig starts the clock at the moment the action ran, with widget w1 on.
func newRig(t *testing.T, register bool) *rig {
	t.Helper()
	g := gatetest.NewMemStore()
	r := &rig{t: t, gate: g, store: outcometest.NewMemStore(g), clock: gatetest.NewFixedClock(outcometest.Epoch), kind: outcometest.NewKind()}
	r.kind.SetState("w1", "on")
	var kinds []gate.ActionKind
	if register {
		kinds = append(kinds, r.kind)
	}
	r.svc = outcome.New(g, r.store, r.clock, kinds)
	return r
}

func (r *rig) sweep() {
	r.t.Helper()
	if err := r.svc.Sweep(context.Background()); err != nil {
		r.t.Fatalf("Sweep: %v", err)
	}
}

// at moves the clock to d after the action and sweeps.
func (r *rig) sweepAt(d time.Duration) {
	r.t.Helper()
	r.clock.Advance(outcometest.Epoch.Add(d).Sub(r.clock.Now()))
	r.sweep()
}

func (r *rig) only() outcome.Outcome {
	r.t.Helper()
	all, err := r.store.List(context.Background(), outcome.Filter{})
	if err != nil || len(all) != 1 {
		r.t.Fatalf("outcomes = %d, %v; want 1", len(all), err)
	}
	return all[0]
}

func (r *rig) deadline() time.Time {
	return outcometest.Epoch.UTC().Truncate(time.Microsecond).Add(outcometest.GoalWindow)
}

func TestMissedIsRecordedAtTheDeadlineNotBefore(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweepAt(outcometest.GoalWindow - time.Second)
	if o := r.only(); o.Status != outcome.StatusPending || o.Goal != "off" || o.SettledAt != nil {
		t.Fatalf("before the deadline: %+v, want pending", o)
	}
	r.sweepAt(outcometest.GoalWindow)
	if o := r.only(); o.Status != outcome.StatusMissed || o.SettledAt == nil || !o.SettledAt.Equal(*o.Deadline) || !o.Deadline.Equal(r.deadline()) {
		t.Errorf("at the deadline: %+v, want missed, settled at the deadline", o)
	}
}

func TestMetIsRecordedAtTheDeadline(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweepAt(10 * time.Second)
	r.kind.SetState("w1", "off")
	r.sweepAt(outcometest.GoalWindow + 30*time.Second) // inside grace
	if o := r.only(); o.Status != outcome.StatusMet || o.SettledAt == nil || !o.SettledAt.Equal(r.deadline()) {
		t.Errorf("outcome = %+v, want met, settled at the deadline", o)
	}
}

func TestLateCheckIsUnknown(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweep()
	r.kind.SetState("w1", "off")
	late := outcometest.GoalWindow + outcome.DefaultGrace + time.Second
	r.sweepAt(late)
	if o := r.only(); o.Status != outcome.StatusUnknown || o.Reason != outcome.ReasonCheckedLate || !o.SettledAt.Equal(outcometest.Epoch.UTC().Truncate(time.Microsecond).Add(late)) {
		t.Errorf("outcome = %+v, want unknown/checked_late", o)
	}
}

func TestReadErrorRetriesUntilGrace(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweep()
	r.kind.FailReads(errors.New("backend down"))
	for _, d := range []time.Duration{outcometest.GoalWindow, outcometest.GoalWindow + time.Minute} {
		r.sweepAt(d)
		if o := r.only(); o.Status != outcome.StatusPending {
			t.Fatalf("after a failed read at +%v: %+v, want still pending", d, o)
		}
	}
	r.kind.FailReads(nil)
	r.kind.SetState("w1", "off")
	r.sweepAt(outcometest.GoalWindow + 90*time.Second)
	if o := r.only(); o.Status != outcome.StatusMet {
		t.Errorf("after the read recovered: %+v, want met", o)
	}
}

func TestReadErrorAtTheEndOfGraceIsUnknown(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweep()
	r.kind.FailReads(errors.New("backend down"))
	r.sweepAt(outcometest.GoalWindow + outcome.DefaultGrace)
	if o := r.only(); o.Status != outcome.StatusUnknown || o.Reason != outcome.ReasonReadFailed {
		t.Errorf("outcome = %+v, want unknown/read_failed", o)
	}
}

func TestSubjectGoneIsUnknown(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweep()
	r.kind.SetState("w1", "")
	r.sweepAt(outcometest.GoalWindow)
	if o := r.only(); o.Status != outcome.StatusUnknown || o.Reason != outcome.ReasonSubjectGone {
		t.Errorf("outcome = %+v, want unknown/subject_gone", o)
	}
}

func TestUnregisteredKindIsUnknown(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweep()
	// A restart without the kind: the pending outcome has nothing to read it with.
	r.svc = outcome.New(r.gate, r.store, r.clock, nil)
	r.sweepAt(outcometest.GoalWindow)
	if o := r.only(); o.Status != outcome.StatusUnknown || o.Reason != outcome.ReasonKindGone {
		t.Errorf("outcome = %+v, want unknown/kind_gone", o)
	}
}

func TestNoGoalIsRecordedOnce(t *testing.T) {
	r := newRig(t, true)
	r.kind.DeclareNoGoal()
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweep()
	first := r.only()
	if first.Status != outcome.StatusNoGoal || first.Deadline != nil || first.SettledAt == nil || !first.SettledAt.Equal(outcometest.Epoch.UTC().Truncate(time.Microsecond)) {
		t.Fatalf("outcome = %+v, want no_goal settled now", first)
	}
	r.sweepAt(time.Minute)
	if again := r.only(); !again.SettledAt.Equal(*first.SettledAt) {
		t.Errorf("second sweep changed the no_goal outcome: %+v", again)
	}
}

func TestSweepTwiceOpensOne(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweep()
	r.sweep()
	r.only()
}

func TestGoalErrorRetriesOnTheNextSweep(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.kind.FailGoal(errors.New("no goal yet"))
	if err := r.svc.Sweep(context.Background()); err == nil {
		t.Fatal("Sweep with a failing Goal returned nil")
	}
	if all, _ := r.store.List(context.Background(), outcome.Filter{}); len(all) != 0 {
		t.Fatalf("outcomes after a failed Goal = %d, want 0", len(all))
	}
	r.kind.FailGoal(nil)
	r.sweep()
	if o := r.only(); o.Status != outcome.StatusPending {
		t.Errorf("outcome = %+v, want pending", o)
	}
}

func TestOnlyRecentExecutedInterventionsAreOpened(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweepAt(outcome.DefaultLookback + 2*time.Minute)
	if all, _ := r.store.List(context.Background(), outcome.Filter{}); len(all) != 0 {
		t.Errorf("outcomes = %d, want none for an action older than the lookback", len(all))
	}
}

func TestTwoSweepersSettleOnce(t *testing.T) {
	g := gatetest.NewMemStore()
	outcometest.CheckConcurrentSweeps(t, outcometest.NewMemStore(g), g)
}
