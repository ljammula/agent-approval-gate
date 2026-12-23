package outcome_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
	"github.com/ljammula/agent-approval-gate/core/outcome"
	"github.com/ljammula/agent-approval-gate/core/outcome/memstore"
	"github.com/ljammula/agent-approval-gate/core/outcome/outcometest"
)

type rig struct {
	t     *testing.T
	gate  *gatetest.MemStore
	store *memstore.Store
	clock *gatetest.FixedClock
	kind  *outcometest.Kind
	svc   *outcome.Service
}

// newRig starts the clock at the moment the action ran, with widget w1 on.
func newRig(t *testing.T, register bool) *rig {
	t.Helper()
	g := gatetest.NewMemStore()
	r := &rig{t: t, gate: g, store: memstore.New(g), clock: gatetest.NewFixedClock(outcometest.Epoch), kind: outcometest.NewKind()}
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
	if o := r.only(); o.Status != outcome.StatusMissed || o.SettledAt == nil || !o.SettledAt.Equal(r.deadline()) || !o.Deadline.Equal(r.deadline()) {
		t.Errorf("at the deadline: %+v, want missed, settled at the sweep that read it, at the deadline", o)
	}
}

func TestMetIsRecordedAtTheDeadline(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweepAt(10 * time.Second)
	r.kind.SetState("w1", "off")
	r.sweepAt(outcometest.GoalWindow + 30*time.Second) // inside grace
	if o := r.only(); o.Status != outcome.StatusMet || o.SettledAt == nil || !o.SettledAt.Equal(r.deadline().Add(30*time.Second)) {
		t.Errorf("outcome = %+v, want met, settled when it was read", o)
	}
}

func TestSettledAtIsTheReadTimeNotTheDeadline(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweep()
	r.sweepAt(outcometest.GoalWindow + 20*time.Second)
	if o := r.only(); o.Status != outcome.StatusMissed || !o.SettledAt.Equal(r.deadline().Add(20*time.Second)) {
		t.Errorf("outcome = %+v, want missed, settled at the sweep 20 s after the deadline", o)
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
	for _, d := range []time.Duration{outcometest.GoalWindow, outcometest.GoalWindow + 20*time.Second} {
		r.sweepAt(d)
		if o := r.only(); o.Status != outcome.StatusPending {
			t.Fatalf("after a failed read at +%v: %+v, want still pending", d, o)
		}
	}
	r.kind.FailReads(nil)
	r.kind.SetState("w1", "off")
	r.sweepAt(outcometest.GoalWindow + 40*time.Second)
	if o := r.only(); o.Status != outcome.StatusMet || o.ReadFailures != 2 {
		t.Errorf("after the read recovered: %+v, want met after 2 failed reads", o)
	}
}

func TestEarlierReadFailureMakesALateCheckReadFailed(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweep()
	r.kind.FailReads(errors.New("backend down"))
	r.sweepAt(outcometest.GoalWindow)
	r.kind.FailReads(nil)
	r.sweepAt(outcometest.GoalWindow + outcome.DefaultGrace + time.Second)
	if o := r.only(); o.Status != outcome.StatusUnknown || o.Reason != outcome.ReasonReadFailed {
		t.Errorf("outcome = %+v, want unknown/read_failed", o)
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

func TestSubjectGoneWhenTheGoalIsSetIsRecordedAtOnce(t *testing.T) {
	r := newRig(t, true)
	r.kind.FailGoal(gate.ErrSubjectNotFound)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweep()
	o := r.only()
	if o.Status != outcome.StatusUnknown || o.Reason != outcome.ReasonSubjectGone || o.SettledAt == nil || o.Deadline != nil {
		t.Errorf("outcome = %+v, want settled unknown/subject_gone with no deadline", o)
	}
	r.kind.FailGoal(nil)
	r.sweepAt(outcometest.GoalWindow)
	if got := r.only(); got.Status != outcome.StatusUnknown {
		t.Errorf("a later sweep changed it to %+v", got)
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

func TestZeroOrPastDeadlineIsBadGoal(t *testing.T) {
	for name, set := range map[string]func(*outcometest.Kind){
		"zero":                 func(k *outcometest.Kind) { k.ZeroDeadline() },
		"not after the action": func(k *outcometest.Kind) { k.SetWindow(0) },
		"before the action":    func(k *outcometest.Kind) { k.SetWindow(-time.Hour) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, true)
			set(r.kind)
			outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
			r.sweep()
			if o := r.only(); o.Status != outcome.StatusUnknown || o.Reason != outcome.ReasonBadGoal || o.Deadline != nil || o.SettledAt == nil {
				t.Errorf("outcome = %+v, want unknown/bad_goal settled at once", o)
			}
		})
	}
}

func TestAPanickingKindDoesNotStopTheSweep(t *testing.T) {
	for _, where := range []string{"goal", "current"} {
		t.Run(where, func(t *testing.T) {
			r := newRig(t, true)
			outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
			r.kind.PanicIn(where)
			r.sweepAt(outcometest.GoalWindow) // must not panic
			if where == "goal" {
				if all, _ := r.store.List(context.Background(), outcome.Filter{}); len(all) != 0 {
					t.Fatalf("outcomes after a panicking Goal = %d, want 0", len(all))
				}
			} else if o := r.only(); o.Status != outcome.StatusPending {
				t.Fatalf("outcome after a panicking Current = %+v, want pending", o)
			}
			r.kind.PanicIn("")
			r.sweepAt(outcometest.GoalWindow + time.Second)
			if o := r.only(); o.Status != outcome.StatusMissed {
				t.Errorf("outcome after the kind recovered = %+v, want missed", o)
			}
		})
	}
}

func TestCancelledSweepSettlesAndRecordsNothing(t *testing.T) {
	for name, readErr := range map[string]error{"read fails": context.Canceled, "read answers": nil} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, true)
			outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
			r.sweep()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r.kind.OnRead(cancel)
			r.kind.SetState("w1", "off")
			if readErr != nil {
				r.kind.FailReads(readErr)
			}
			r.clock.Advance(outcometest.GoalWindow)
			if err := r.svc.Sweep(ctx); err != nil && !errors.Is(err, context.Canceled) {
				t.Fatalf("Sweep: %v", err)
			}
			if o := r.only(); o.Status != outcome.StatusPending || o.ReadFailures != 0 {
				t.Errorf("outcome = %+v, want still pending with no failed read recorded", o)
			}
		})
	}
}

func TestTwoSweepersSettleOnce(t *testing.T) {
	g := gatetest.NewMemStore()
	outcometest.CheckConcurrentSweeps(t, memstore.New(g), g)
}

// slowReads makes each read take the next duration of the fake clock.
func (r *rig) slowReads(durations ...time.Duration) {
	r.kind.OnRead(func() {
		if len(durations) == 0 {
			return
		}
		r.clock.Advance(durations[0])
		durations = durations[1:]
	})
}

// byWidget is the outcomes by their subject id.
func (r *rig) byWidget() map[string]outcome.Outcome {
	r.t.Helper()
	all, err := r.store.List(context.Background(), outcome.Filter{})
	if err != nil {
		r.t.Fatalf("List: %v", err)
	}
	m := map[string]outcome.Outcome{}
	for _, o := range all {
		m[o.Subject.ID] = o
	}
	return m
}

func TestSlowReadOfOneDoesNotLateAnother(t *testing.T) {
	late := outcome.ReasonCheckedLate
	for name, tc := range map[string]struct {
		first, second             time.Duration // how long each read takes
		firstStatus, secondStatus outcome.Status
		firstReason, secondReason outcome.Reason
		firstEnd, secondEnd       time.Duration // when each settles, after the sweep starts
	}{
		"second read ends past the grace": {
			first: 30 * time.Second, second: 30 * time.Second,
			firstStatus: outcome.StatusMissed, secondStatus: outcome.StatusUnknown, secondReason: late,
			firstEnd: 30 * time.Second, secondEnd: 60 * time.Second,
		},
		"first read takes 100 s": {
			first: 100 * time.Second, second: time.Second,
			firstStatus: outcome.StatusUnknown, firstReason: late, secondStatus: outcome.StatusUnknown, secondReason: late,
			firstEnd: 100 * time.Second, secondEnd: 100 * time.Second,
		},
		"both in time": {
			first: 10 * time.Second, second: 10 * time.Second,
			firstStatus: outcome.StatusMissed, secondStatus: outcome.StatusMissed,
			firstEnd: 10 * time.Second, secondEnd: 20 * time.Second,
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, true)
			outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
			outcometest.Executed(t, r.gate, "w2", outcometest.Epoch.Add(time.Second))
			r.kind.SetState("w2", "on")
			r.sweep()
			start := outcometest.GoalWindow + time.Second // both are due
			r.slowReads(tc.first, tc.second)
			r.sweepAt(start)
			got := r.byWidget()
			for id, want := range map[string]struct {
				status outcome.Status
				reason outcome.Reason
				end    time.Duration
			}{
				"w1": {tc.firstStatus, tc.firstReason, tc.firstEnd},
				"w2": {tc.secondStatus, tc.secondReason, tc.secondEnd},
			} {
				o, at := got[id], outcometest.Epoch.UTC().Truncate(time.Microsecond).Add(start+want.end)
				if o.Status != want.status || o.Reason != want.reason || o.SettledAt == nil || !o.SettledAt.Equal(at) {
					t.Errorf("%s = %+v, want %s/%s settled at %v", id, o, want.status, want.reason, at)
				}
			}
		})
	}
}

func TestReadThatCrossesTheEndOfGraceIsCheckedLate(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweep()
	r.kind.SetState("w1", "off")
	r.slowReads(outcome.DefaultGrace + time.Second)
	r.sweepAt(outcometest.GoalWindow) // the read begins at the deadline, in time
	want := r.deadline().Add(outcome.DefaultGrace + time.Second)
	if o := r.only(); o.Status != outcome.StatusUnknown || o.Reason != outcome.ReasonCheckedLate || o.SettledAt == nil || !o.SettledAt.Equal(want) {
		t.Errorf("outcome = %+v, want unknown/checked_late settled at %v", o, want)
	}
}

func TestReadFailedByAnOutcomesOwnTime(t *testing.T) {
	r := newRig(t, true)
	outcometest.Executed(t, r.gate, "w1", outcometest.Epoch)
	r.sweep()
	r.kind.FailReads(errors.New("backend down"))
	r.slowReads(outcome.DefaultGrace)
	r.sweepAt(outcometest.GoalWindow) // the failed read ends at the end of the grace
	if o := r.only(); o.Status != outcome.StatusUnknown || o.Reason != outcome.ReasonReadFailed {
		t.Errorf("outcome = %+v, want unknown/read_failed", o)
	}
}
