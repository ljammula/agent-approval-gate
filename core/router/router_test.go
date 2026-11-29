package router_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
	"github.com/ljammula/agent-approval-gate/core/router"
	"github.com/ljammula/agent-approval-gate/core/router/routertest"
)

var start = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

var (
	agentA = gate.Principal{ID: "a1", Role: gate.RoleAgent}
	agentB = gate.Principal{ID: "a2", Role: gate.RoleAgent}
	person = gate.Principal{ID: "p1", Role: gate.RolePerson}
)

type rig struct {
	r      *router.Router
	alerts *routertest.FakeAlerts
	clock  *gatetest.FixedClock
	store  *routertest.MemTaskStore
}

func newRig(t *testing.T, reg router.Registry, perHour int, alerts ...router.AlertRef) rig {
	t.Helper()
	g := rig{alerts: routertest.NewFakeAlerts(alerts...), clock: gatetest.NewFixedClock(start), store: routertest.NewMemTaskStore()}
	var err error
	if g.r, err = router.New(g.store, g.alerts, g.clock, reg, perHour); err != nil {
		t.Fatalf("New: %v", err)
	}
	return g
}

func defaultReg() router.Registry {
	return router.Registry{Owners: map[string][]string{"a1": {"stuck", "late"}, "a2": {"claim"}}}
}

func alert(kind, id string, priority int, opened time.Time) router.AlertRef {
	return router.AlertRef{Kind: kind, Subject: gate.Subject{Kind: "widget", ID: id}, Payload: []byte(`{"id":"` + id + `"}`), Priority: priority, OpenedAt: opened}
}

func (g rig) claim(t *testing.T, by gate.Principal) *router.Task {
	t.Helper()
	task, err := g.r.Claim(context.Background(), by, by.ID)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	return task
}

func TestTheOwnerGetsAnAlertOfItsKind(t *testing.T) {
	g := newRig(t, defaultReg(), 0, alert("stuck", "w1", 0, start))
	task := g.claim(t, agentA)
	if task == nil || task.Kind != "stuck" || task.Subject != (gate.Subject{Kind: "widget", ID: "w1"}) || task.Agent != "a1" ||
		string(task.Payload) != `{"id":"w1"}` || !task.ClaimedAt.Equal(start) || task.ID == uuid.Nil {
		t.Errorf("task = %+v, want the stuck alert for w1", task)
	}
	if other := g.claim(t, agentB); other != nil {
		t.Errorf("a2 got %+v for a kind it does not own", other)
	}
}

func TestKindsNobodyOwnsAreNeverHandedOut(t *testing.T) {
	g := newRig(t, defaultReg(), 0, alert("mystery", "w1", 9, start))
	if task := g.claim(t, agentA); task != nil {
		t.Errorf("got %+v, want nil", task)
	}
}

func TestWhoMayClaimAndFinish(t *testing.T) {
	g := newRig(t, defaultReg(), 0, alert("stuck", "w1", 0, start))
	ctx := context.Background()
	if _, err := g.r.Claim(ctx, agentA, "nobody"); !errors.Is(err, router.ErrNotThisAgent) {
		t.Errorf("agent claiming for another name = %v, want ErrNotThisAgent", err)
	}
	ghost := gate.Principal{ID: "ghost", Role: gate.RoleAgent}
	if _, err := g.r.Claim(ctx, ghost, "ghost"); !errors.Is(err, router.ErrUnknownAgent) {
		t.Errorf("unknown agent = %v, want ErrUnknownAgent", err)
	}
	if _, err := g.r.Claim(ctx, gate.Principal{}, "a1"); !errors.Is(err, gate.ErrNoPrincipal) {
		t.Errorf("empty principal = %v, want ErrNoPrincipal", err)
	}
	if _, err := g.r.Claim(ctx, gate.Principal{Role: gate.RoleAgent}, "a1"); !errors.Is(err, gate.ErrNoPrincipal) {
		t.Errorf("agent without id = %v, want ErrNoPrincipal", err)
	}
	if _, err := g.r.Claim(ctx, person, "p1"); !errors.Is(err, router.ErrNotThisAgent) {
		t.Errorf("person claiming = %v, want ErrNotThisAgent", err)
	}
	if _, err := g.r.Claim(ctx, gate.Principal{ID: "a1", Role: gate.RolePerson}, "a1"); !errors.Is(err, router.ErrNotThisAgent) {
		t.Errorf("person named like the agent = %v, want ErrNotThisAgent", err)
	}
	task := g.claim(t, agentA)
	if err := g.r.Finish(ctx, agentB, task.ID, router.OutcomeWaited, ""); !errors.Is(err, router.ErrTaskNotFound) {
		t.Errorf("another agent finishing = %v, want ErrTaskNotFound", err)
	}
	if err := g.r.Finish(ctx, person, task.ID, router.OutcomeWaited, ""); !errors.Is(err, router.ErrNotThisAgent) {
		t.Errorf("person finishing = %v, want ErrNotThisAgent", err)
	}
	if err := g.r.Finish(ctx, gate.Principal{}, task.ID, router.OutcomeWaited, ""); !errors.Is(err, gate.ErrNoPrincipal) {
		t.Errorf("empty principal finishing = %v, want ErrNoPrincipal", err)
	}
	if err := g.r.Finish(ctx, agentA, uuid.New(), router.OutcomeWaited, ""); !errors.Is(err, router.ErrTaskNotFound) {
		t.Errorf("unknown task = %v, want ErrTaskNotFound", err)
	}
}

func TestOneTaskPerKindAndSubjectPerThirtyMinutes(t *testing.T) {
	g := newRig(t, defaultReg(), 0, alert("stuck", "w1", 0, start))
	if g.claim(t, agentA) == nil {
		t.Fatal("first claim = nil")
	}
	if task := g.claim(t, agentA); task != nil {
		t.Errorf("second claim at once = %+v, want nil", task)
	}
	g.clock.Advance(29 * time.Minute)
	if task := g.claim(t, agentA); task != nil {
		t.Errorf("claim after 29 minutes = %+v, want nil", task)
	}
	g.clock.Advance(2 * time.Minute)
	if task := g.claim(t, agentA); task == nil {
		t.Error("claim after 31 minutes = nil, want a task")
	}
}

func TestTheSameSubjectWithAnotherKindIsAnotherTask(t *testing.T) {
	g := newRig(t, defaultReg(), 0, alert("stuck", "w1", 0, start), alert("late", "w1", 0, start))
	first, second := g.claim(t, agentA), g.claim(t, agentA)
	if first == nil || second == nil || first.Kind == second.Kind {
		t.Errorf("tasks = %+v, %+v; want one of each kind", first, second)
	}
}

func TestADuplicateMovesOnToTheNextCandidate(t *testing.T) {
	g := newRig(t, defaultReg(), 0, alert("stuck", "w1", 5, start))
	g.claim(t, agentA)
	g.alerts.Set(alert("stuck", "w1", 5, start), alert("stuck", "w2", 1, start))
	task := g.claim(t, agentA)
	if task == nil || task.Subject.ID != "w2" {
		t.Errorf("task = %+v, want the alert for w2", task)
	}
}

func TestTheBudgetIsSixtyAnHourByDefault(t *testing.T) {
	var open []router.AlertRef
	for i := range 70 {
		open = append(open, alert("stuck", fmt.Sprint("w", i), 0, start))
	}
	g := newRig(t, defaultReg(), 0, open...)
	for i := range 60 {
		if g.claim(t, agentA) == nil {
			t.Fatalf("claim %d = nil, want a task", i+1)
		}
	}
	if task := g.claim(t, agentA); task != nil {
		t.Errorf("claim 61 = %+v, want nil", task)
	}
	g.clock.Advance(time.Hour + time.Second)
	if g.claim(t, agentA) == nil {
		t.Error("claim in the next hour = nil, want a task")
	}
}

func TestAConfiguredBudgetAppliesAndCountsScheduledTasks(t *testing.T) {
	reg := defaultReg()
	reg.Scheduled = map[string]time.Duration{"late": time.Hour}
	g := newRig(t, reg, 2, alert("stuck", "w1", 0, start), alert("stuck", "w2", 0, start))
	if first := g.claim(t, agentA); first == nil || first.Kind != "late" {
		t.Fatalf("first claim = %+v, want the scheduled task", first)
	}
	if second := g.claim(t, agentA); second == nil || second.Subject.ID != "w1" {
		t.Fatalf("second claim = %+v, want w1", second)
	}
	if third := g.claim(t, agentA); third != nil {
		t.Errorf("third claim on a budget of 2 = %+v, want nil", third)
	}
}

func TestAnAlertSourceErrorIsReturned(t *testing.T) {
	g := newRig(t, defaultReg(), 0)
	boom := errors.New("source down")
	g.alerts.Fail(boom)
	if _, err := g.r.Claim(context.Background(), agentA, "a1"); !errors.Is(err, boom) {
		t.Errorf("Claim = %v, want the source error", err)
	}
}

// A scheduled period does not depend on the alert source: an outage there still hands out the
// period task, and only then reports the source error.
func TestAScheduledTaskIsClaimedWhileTheAlertSourceIsDown(t *testing.T) {
	reg := defaultReg()
	reg.Scheduled = map[string]time.Duration{"late": 24 * time.Hour}
	g := newRig(t, reg, 0)
	boom := errors.New("source down")
	g.alerts.Fail(boom)
	task, err := g.r.Claim(context.Background(), agentA, "a1")
	if err != nil || task == nil || task.Kind != "late" {
		t.Fatalf("Claim = %+v, %v; want the late period task", task, err)
	}
	if _, err := g.r.Claim(context.Background(), agentA, "a1"); !errors.Is(err, boom) {
		t.Errorf("second Claim = %v, want the source error", err)
	}
}

func TestAHigherPriorityAlertIsClaimedBeforeALowerOne(t *testing.T) {
	g := newRig(t, defaultReg(), 0, alert("stuck", "low", 1, start), alert("stuck", "high", 8, start))
	if task := g.claim(t, agentA); task == nil || task.Subject.ID != "high" || task.Priority != 8 {
		t.Errorf("task = %+v, want high at priority 8", task)
	}
}

func TestAnOldLowPriorityAlertIsClaimedWithinTwoClaims(t *testing.T) {
	var open []router.AlertRef
	for i := range 20 {
		open = append(open, alert("stuck", fmt.Sprint("fresh", i), 9, start))
	}
	open = append(open, alert("late", "old", 0, start.Add(-90*time.Minute)))
	g := newRig(t, defaultReg(), 0, open...)
	first, second := g.claim(t, agentA), g.claim(t, agentA)
	if first == nil || second == nil || (first.Subject.ID != "old" && second.Subject.ID != "old") {
		t.Errorf("claims = %+v, %+v; want the old alert among them", first, second)
	}
}

func TestPriorityOutsideTheRangeIsClamped(t *testing.T) {
	g := newRig(t, defaultReg(), 0, alert("stuck", "big", 50, start), alert("late", "neg", -4, start))
	big, neg := g.claim(t, agentA), g.claim(t, agentA)
	if big == nil || neg == nil || big.Priority != 9 || neg.Priority != 0 {
		t.Errorf("claims = %+v, %+v; want priorities 9 and 0", big, neg)
	}
}

func TestAScheduledKindGivesItsOwnerOnePeriodTaskBeforeAlerts(t *testing.T) {
	reg := defaultReg()
	reg.Scheduled = map[string]time.Duration{"late": 24 * time.Hour, "orphan": time.Hour}
	g := newRig(t, reg, 0, alert("stuck", "w1", 9, start))
	task := g.claim(t, agentA)
	want := gate.Subject{Kind: "period", ID: "2029-12-31T00:00:00Z"}
	if task == nil || task.Kind != "late" || task.Subject != want {
		t.Fatalf("first task = %+v, want the late task for %v", task, want)
	}
	if next := g.claim(t, agentA); next == nil || next.Kind != "stuck" {
		t.Errorf("second task = %+v, want the alert", next)
	}
	if again := g.claim(t, agentA); again != nil {
		t.Errorf("third task = %+v, want nil (the period is done)", again)
	}
	g.clock.Advance(24 * time.Hour)
	if next := g.claim(t, agentA); next == nil || next.Subject.ID != "2030-01-01T00:00:00Z" {
		t.Errorf("task a day later = %+v, want the next period", next)
	}
	if orphan := g.claim(t, agentB); orphan != nil {
		t.Errorf("a2 got %+v; a scheduled kind with no owner makes no task", orphan)
	}
}

func TestFinishRecordsAnOutcomeOnce(t *testing.T) {
	g := newRig(t, defaultReg(), 0, alert("stuck", "w1", 0, start))
	task := g.claim(t, agentA)
	ctx := context.Background()
	if err := g.r.Finish(ctx, agentA, task.ID, "nonsense", ""); !errors.Is(err, router.ErrBadOutcome) {
		t.Errorf("unknown outcome = %v, want ErrBadOutcome", err)
	}
	if err := g.r.Finish(ctx, agentA, task.ID, router.OutcomeProposed, strings.Repeat("x", 1001)); !errors.Is(err, router.ErrNoteTooLong) {
		t.Errorf("long note = %v, want ErrNoteTooLong", err)
	}
	if err := g.r.Finish(ctx, agentA, task.ID, router.OutcomeProposed, strings.Repeat("é", 1000)); err != nil {
		t.Fatalf("Finish with a note of 1000 runes: %v", err)
	}
	if err := g.r.Finish(ctx, agentA, task.ID, router.OutcomeFailed, ""); !errors.Is(err, router.ErrAlreadyFinished) {
		t.Errorf("second Finish = %v, want ErrAlreadyFinished", err)
	}
}

func TestNewRejectsABadRegistry(t *testing.T) {
	two := router.Registry{Owners: map[string][]string{"a1": {"stuck"}, "a2": {"stuck"}}}
	same := router.Registry{Owners: map[string][]string{"a1": {"stuck", "stuck"}}}
	zero := router.Registry{Owners: map[string][]string{"a1": {"stuck"}}, Scheduled: map[string]time.Duration{"stuck": 0}}
	neg := router.Registry{Scheduled: map[string]time.Duration{"x": -time.Hour}}
	for name, reg := range map[string]router.Registry{"two owners": two, "one owner twice": same, "zero period": zero, "negative period": neg} {
		if _, err := router.New(routertest.NewMemTaskStore(), routertest.NewFakeAlerts(), gatetest.NewFixedClock(start), reg, 0); err == nil {
			t.Errorf("%s: New = nil error, want one", name)
		}
	}
}

func TestMemTaskStoreMeetsContract(t *testing.T) {
	routertest.RunTaskStoreContract(t, func(*testing.T) router.TaskStore { return routertest.NewMemTaskStore() })
}

func TestABacklogOfOneKindDoesNotStarveAnother(t *testing.T) {
	var open []router.AlertRef
	for i := range 10 {
		open = append(open, alert("stuck", fmt.Sprint("s", i), 4, start))
	}
	open = append(open, alert("late", "l0", 4, start))
	g := newRig(t, defaultReg(), 0, open...)
	first, second := g.claim(t, agentA), g.claim(t, agentA)
	if first == nil || second == nil || first.Subject.ID != "s0" || second.Subject.ID != "l0" {
		t.Errorf("claims = %+v, %+v; want s0 then l0", first, second)
	}
}

func TestACandidateTheStoreRefusesIsSkipped(t *testing.T) {
	g := newRig(t, defaultReg(), 0, alert("stuck", "bad", 9, start), alert("stuck", "good", 1, start))
	g.store.Refuse("bad")
	task := g.claim(t, agentA)
	if task == nil || task.Subject.ID != "good" {
		t.Errorf("claim = %+v, want the task for good", task)
	}
}

type brokenStore struct{ router.TaskStore }

var errDown = errors.New("connection refused")

func (brokenStore) ClaimTask(context.Context, router.Task, router.ClaimLimits) (router.ClaimResult, error) {
	return router.Claimed, errDown
}

func TestAnInfrastructureErrorIsReturnedAtOnce(t *testing.T) {
	g := newRig(t, defaultReg(), 0, alert("stuck", "a", 9, start), alert("stuck", "b", 1, start))
	r, err := router.New(brokenStore{g.store}, g.alerts, g.clock, defaultReg(), 0)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	task, err := r.Claim(context.Background(), agentA, "a1")
	if task != nil || !errors.Is(err, errDown) {
		t.Errorf("Claim = %+v, %v; want nil and %v", task, err, errDown)
	}
}
