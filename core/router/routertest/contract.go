package routertest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/router"
)

var epoch = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

// RunTaskStoreContract checks the behaviours every router.TaskStore must have. newStore returns
// an empty store for each call.
func RunTaskStoreContract(t *testing.T, newStore func(t *testing.T) router.TaskStore) {
	t.Helper()
	cases := []struct {
		name string
		run  func(t *testing.T, s router.TaskStore)
	}{
		{"claim and info", contractClaimInfo},
		{"dedupe by kind and subject", contractDedupe},
		{"budget counts the agent's recent tasks", contractBudget},
		{"budget is checked before dedupe", contractBudgetFirst},
		{"claimed at the window edge is outside it", contractWindowEdge},
		{"a stored id is invalid", contractIDStored},
		{"finish once", contractFinish},
		{"claims under concurrency keep the budget", contractConcurrentBudget},
		{"claims under concurrency keep the dedupe", contractConcurrentDedupe},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, newStore(t)) })
	}
}

func task(agent, kind, subjectID string, at time.Time) router.Task {
	return router.Task{
		ID: uuid.New(), Agent: agent, Kind: kind, Subject: gate.Subject{Kind: "widget", ID: subjectID},
		Payload: []byte(`{"n":1}`), Priority: 3, ClaimedAt: at,
	}
}

// limits allows budget claims in the hour before at and treats a task of the same kind and
// subject in the 30 minutes before at as a duplicate.
func limits(at time.Time, budget int) router.ClaimLimits {
	return router.ClaimLimits{DedupeSince: at.Add(-30 * time.Minute), BudgetSince: at.Add(-time.Hour), Budget: budget}
}

func mustClaim(t *testing.T, s router.TaskStore, tk router.Task, lim router.ClaimLimits) {
	t.Helper()
	res, err := s.ClaimTask(context.Background(), tk, lim)
	if err != nil || res != router.Claimed {
		t.Fatalf("ClaimTask(%s %s) = %v, %v; want Claimed", tk.Kind, tk.Subject.ID, res, err)
	}
}

func contractClaimInfo(t *testing.T, s router.TaskStore) {
	ctx := context.Background()
	tk := task("a1", "k1", "w1", epoch)
	mustClaim(t, s, tk, limits(epoch, 5))
	got, err := s.Info(ctx, tk.ID)
	want := router.TaskInfo{Agent: "a1", Subject: gate.Subject{Kind: "widget", ID: "w1"}}
	if err != nil || got != want {
		t.Errorf("Info = %+v, %v; want %+v", got, err, want)
	}
	if _, err := s.Info(ctx, uuid.New()); !errors.Is(err, router.ErrTaskNotFound) {
		t.Errorf("Info unknown = %v, want ErrTaskNotFound", err)
	}
}

func contractDedupe(t *testing.T, s router.TaskStore) {
	ctx := context.Background()
	mustClaim(t, s, task("a1", "k1", "w1", epoch), limits(epoch, 9))
	at := epoch.Add(10 * time.Minute)
	if res, err := s.ClaimTask(ctx, task("a1", "k1", "w1", at), limits(at, 9)); err != nil || res != router.Duplicate {
		t.Errorf("same kind and subject = %v, %v; want Duplicate", res, err)
	}
	mustClaim(t, s, task("a1", "k2", "w1", at), limits(at, 9))
	mustClaim(t, s, task("a1", "k1", "w2", at), limits(at, 9))
	late := epoch.Add(31 * time.Minute)
	mustClaim(t, s, task("a1", "k1", "w1", late), limits(late, 9))
}

func contractBudget(t *testing.T, s router.TaskStore) {
	ctx := context.Background()
	mustClaim(t, s, task("a1", "k1", "w1", epoch), limits(epoch, 2))
	mustClaim(t, s, task("a1", "k1", "w2", epoch), limits(epoch, 2))
	if res, err := s.ClaimTask(ctx, task("a1", "k1", "w3", epoch), limits(epoch, 2)); err != nil || res != router.OverBudget {
		t.Errorf("third claim on a budget of 2 = %v, %v; want OverBudget", res, err)
	}
	mustClaim(t, s, task("a2", "k1", "w3", epoch), limits(epoch, 2))
	later := epoch.Add(61 * time.Minute)
	mustClaim(t, s, task("a1", "k1", "w3", later), limits(later, 2))
}

func contractBudgetFirst(t *testing.T, s router.TaskStore) {
	mustClaim(t, s, task("a1", "k1", "w1", epoch), limits(epoch, 1))
	res, err := s.ClaimTask(context.Background(), task("a1", "k1", "w1", epoch), limits(epoch, 1))
	if err != nil || res != router.OverBudget {
		t.Errorf("duplicate over budget = %v, %v; want OverBudget", res, err)
	}
}

func contractWindowEdge(t *testing.T, s router.TaskStore) {
	mustClaim(t, s, task("a1", "k1", "w1", epoch), limits(epoch, 9))
	at := epoch.Add(30 * time.Minute)
	mustClaim(t, s, task("a1", "k1", "w1", at), limits(at, 9))
	one := epoch.Add(2 * time.Hour)
	mustClaim(t, s, task("a1", "k9", "w1", one), limits(one, 1))
	edge := one.Add(time.Hour)
	mustClaim(t, s, task("a1", "k9", "w2", edge), limits(edge, 1))
}

func contractIDStored(t *testing.T, s router.TaskStore) {
	tk := task("a1", "k1", "w1", epoch)
	mustClaim(t, s, tk, limits(epoch, 9))
	again := task("a1", "k2", "w2", epoch)
	again.ID = tk.ID
	if _, err := s.ClaimTask(context.Background(), again, limits(epoch, 9)); !errors.Is(err, gate.ErrInvalid) {
		t.Errorf("a stored id = %v, want ErrInvalid", err)
	}
}

func contractFinish(t *testing.T, s router.TaskStore) {
	ctx := context.Background()
	tk := task("a1", "k1", "w1", epoch)
	mustClaim(t, s, tk, limits(epoch, 9))
	if err := s.FinishTask(ctx, tk.ID, router.OutcomeWaited, "n", epoch); err != nil {
		t.Fatalf("FinishTask: %v", err)
	}
	if err := s.FinishTask(ctx, tk.ID, router.OutcomeFailed, "", epoch); !errors.Is(err, router.ErrAlreadyFinished) {
		t.Errorf("second FinishTask = %v, want ErrAlreadyFinished", err)
	}
	if err := s.FinishTask(ctx, uuid.New(), router.OutcomeWaited, "", epoch); !errors.Is(err, router.ErrTaskNotFound) {
		t.Errorf("FinishTask unknown = %v, want ErrTaskNotFound", err)
	}
	if info, _ := s.Info(ctx, tk.ID); !info.Finished {
		t.Error("Info after FinishTask: Finished = false")
	}
}

// results claims n tasks at once, built by mk(i), and counts the results.
func results(t *testing.T, s router.TaskStore, n int, mk func(i int) router.Task, lim router.ClaimLimits) map[router.ClaimResult]int {
	t.Helper()
	out := make(chan router.ClaimResult, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			res, err := s.ClaimTask(context.Background(), mk(i), lim)
			if err != nil {
				t.Errorf("ClaimTask: %v", err)
			}
			out <- res
		})
	}
	wg.Wait()
	close(out)
	counts := map[router.ClaimResult]int{}
	for r := range out {
		counts[r]++
	}
	return counts
}

func contractConcurrentBudget(t *testing.T, s router.TaskStore) {
	got := results(t, s, 20, func(i int) router.Task { return task("a1", "k1", string(rune('a'+i)), epoch) }, limits(epoch, 5))
	if got[router.Claimed] != 5 || got[router.OverBudget] != 15 {
		t.Errorf("20 claims on a budget of 5 = %v; want 5 Claimed, 15 OverBudget", got)
	}
}

func contractConcurrentDedupe(t *testing.T, s router.TaskStore) {
	got := results(t, s, 20, func(int) router.Task { return task("a1", "k1", "w1", epoch) }, limits(epoch, 50))
	if got[router.Claimed] != 1 || got[router.Duplicate] != 19 {
		t.Errorf("20 claims of one subject = %v; want 1 Claimed, 19 Duplicate", got)
	}
}
