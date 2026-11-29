package outcometest

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
	"github.com/ljammula/agent-approval-gate/core/outcome"
)

// CheckConcurrentSweeps runs 8 sweeps at once over one executed action whose goal is missed at its
// deadline, and checks that exactly one outcome exists and it is settled as missed at the deadline.
func CheckConcurrentSweeps(t *testing.T, s outcome.Store, g gate.Store) {
	t.Helper()
	ctx := context.Background()
	kind := NewKind()
	kind.SetState("w1", "on")
	iv := Executed(t, g, "w1", Epoch)
	clk := gatetest.NewFixedClock(Epoch.Add(GoalWindow))
	svc := outcome.New(g, s, clk, []gate.ActionKind{kind})

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := svc.Sweep(ctx); err != nil {
				t.Errorf("Sweep: %v", err)
			}
		}()
	}
	wg.Wait()

	all, err := s.List(ctx, outcome.Filter{})
	if err != nil || len(all) != 1 {
		t.Fatalf("outcomes after 8 sweeps = %d, %v; want 1", len(all), err)
	}
	want := Epoch.Add(GoalWindow).UTC().Truncate(time.Microsecond)
	if o := all[0]; o.InterventionID != iv.ID || o.Status != outcome.StatusMissed || o.SettledAt == nil || !o.SettledAt.Equal(want) {
		t.Errorf("outcome = %+v, want missed, settled at %v", o, want)
	}
}
