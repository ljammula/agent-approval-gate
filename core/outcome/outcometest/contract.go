package outcometest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
)

// RunStoreContract checks the behaviours every outcome.Store must have. newStore returns an empty
// store for each call, with the gate store it checks outcomes against.
func RunStoreContract(t *testing.T, newStore func(t *testing.T) (outcome.Store, gate.Store)) {
	t.Helper()
	cases := []struct {
		name string
		run  func(t *testing.T, s outcome.Store, g gate.Store)
	}{
		{"open and get", contractOpenGet},
		{"one outcome per intervention", contractOnePer},
		{"open under concurrency keeps one", contractConcurrentOpen},
		{"open for an unknown intervention", contractUnknownIntervention},
		{"known", contractKnown},
		{"due sequence and edge", contractDue},
		{"open refuses a row that disagrees with its status", contractOpenInvalid},
		{"record read failures", contractReadFailures},
		{"settle once", contractSettle},
		{"settle under concurrency has one winner", contractConcurrentSettle},
		{"settle and get unknown", contractUnknown},
		{"list newest first with filters", contractList},
		{"list limit", contractListLimit},
		{"returned values are copies", contractCopies},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, g := newStore(t)
			c.run(t, s, g)
		})
	}
}

// pending is a pending outcome for iv, due offset after the epoch.
func pending(iv gate.Intervention, deadline time.Duration) outcome.Outcome {
	d := Epoch.Add(deadline)
	return outcome.Outcome{
		InterventionID: iv.ID, Kind: iv.Kind, Subject: iv.Subject, Goal: "off",
		Status: outcome.StatusPending, ExecutedAt: *iv.ExecutedAt, Deadline: &d,
	}
}

func mustOpen(t *testing.T, s outcome.Store, o outcome.Outcome) outcome.Outcome {
	t.Helper()
	got, err := s.Open(context.Background(), o)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return got
}

func contractOpenGet(t *testing.T, s outcome.Store, g gate.Store) {
	iv := Executed(t, g, "w1", Epoch)
	saved := mustOpen(t, s, pending(iv, time.Minute))
	got, err := s.Get(context.Background(), iv.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	wantAt := time.Date(2030, 1, 1, 12, 0, 0, 123456000, time.UTC)
	wantDeadline := wantAt.Add(time.Minute)
	for _, have := range []outcome.Outcome{saved, got} {
		if have.InterventionID != iv.ID || have.Kind != KindName || have.Subject != iv.Subject || have.Goal != "off" ||
			have.Status != outcome.StatusPending || have.Reason != "" || have.SettledAt != nil ||
			!have.ExecutedAt.Equal(wantAt) || have.Deadline == nil || !have.Deadline.Equal(wantDeadline) {
			t.Errorf("outcome = %+v, want the one opened", have)
		}
	}
	if got.ExecutedAt.Location() != time.UTC || got.Deadline.Location() != time.UTC {
		t.Errorf("times are not in UTC: %v, %v", got.ExecutedAt.Location(), got.Deadline.Location())
	}
	noGoal := outcome.Outcome{InterventionID: Executed(t, g, "w2", Epoch).ID, Kind: KindName, Status: outcome.StatusNoGoal, ExecutedAt: Epoch, SettledAt: &wantAt}
	if got := mustOpen(t, s, noGoal); got.Deadline != nil || got.SettledAt == nil || !got.SettledAt.Equal(wantAt) || got.Status != outcome.StatusNoGoal {
		t.Errorf("no_goal outcome = %+v, want no deadline and settled", got)
	}
}

func contractOnePer(t *testing.T, s outcome.Store, g gate.Store) {
	iv := Executed(t, g, "w1", Epoch)
	first := mustOpen(t, s, pending(iv, time.Minute))
	second := pending(iv, time.Hour)
	second.Goal = "second"
	if got := mustOpen(t, s, second); got.Goal != first.Goal || !got.Deadline.Equal(*first.Deadline) {
		t.Errorf("second Open = %+v, want the first outcome", got)
	}
	if got, _ := s.List(context.Background(), outcome.Filter{}); len(got) != 1 {
		t.Errorf("outcomes stored = %d, want 1", len(got))
	}
}

func contractConcurrentOpen(t *testing.T, s outcome.Store, g gate.Store) {
	iv := Executed(t, g, "w1", Epoch)
	goals := make(chan string, 10)
	for i := range 10 {
		go func() {
			o := pending(iv, time.Minute)
			o.Goal = fmt.Sprint("goal", i)
			got, err := s.Open(context.Background(), o)
			if err != nil {
				t.Errorf("Open: %v", err)
			}
			goals <- got.Goal
		}()
	}
	seen := map[string]bool{}
	for range 10 {
		seen[<-goals] = true
	}
	if len(seen) != 1 {
		t.Errorf("10 concurrent opens returned %d different outcomes, want 1", len(seen))
	}
}

func contractUnknownIntervention(t *testing.T, s outcome.Store, _ gate.Store) {
	ghost := gate.Intervention{ID: uuid.New(), Kind: KindName, ExecutedAt: &Epoch}
	if _, err := s.Open(context.Background(), pending(ghost, time.Minute)); !errors.Is(err, gate.ErrNotFound) {
		t.Errorf("Open for an unknown intervention = %v, want gate.ErrNotFound", err)
	}
}

func contractKnown(t *testing.T, s outcome.Store, g gate.Store) {
	ctx := context.Background()
	a, b := Executed(t, g, "w1", Epoch), Executed(t, g, "w2", Epoch)
	mustOpen(t, s, pending(a, time.Minute))
	got, err := s.Known(ctx, []uuid.UUID{a.ID, b.ID, uuid.New()})
	if err != nil || len(got) != 1 || !got[a.ID] {
		t.Errorf("Known = %v, %v; want only %s", got, err, a.ID)
	}
	if got, err := s.Known(ctx, nil); err != nil || len(got) != 0 {
		t.Errorf("Known(nil) = %v, %v; want none", got, err)
	}
}

func contractDue(t *testing.T, s outcome.Store, g gate.Store) {
	ctx := context.Background()
	late := Executed(t, g, "w1", Epoch)
	early := Executed(t, g, "w2", Epoch)
	edge := Executed(t, g, "w3", Epoch)
	future := Executed(t, g, "w4", Epoch)
	settled := Executed(t, g, "w5", Epoch)
	mustOpen(t, s, pending(late, 3*time.Minute))
	mustOpen(t, s, pending(early, time.Minute))
	mustOpen(t, s, pending(edge, 2*time.Minute))
	mustOpen(t, s, pending(future, time.Hour))
	mustOpen(t, s, pending(settled, 30*time.Second))
	if _, err := s.Settle(ctx, settled.ID, outcome.Settlement{Status: outcome.StatusMet, At: Epoch}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		now   time.Duration
		limit int
		want  []uuid.UUID
	}{
		{"before any deadline", 59 * time.Second, 10, nil},
		{"deadline equal to now is due", time.Minute, 10, []uuid.UUID{early.ID}},
		{"earliest first", 3 * time.Minute, 10, []uuid.UUID{early.ID, edge.ID, late.ID}},
		{"limit", 3 * time.Minute, 2, []uuid.UUID{early.ID, edge.ID}},
	}
	for _, c := range cases {
		got, err := s.Due(ctx, Epoch.Add(c.now), c.limit)
		if err != nil || len(got) != len(c.want) {
			t.Errorf("%s: Due = %d outcomes, %v; want %d", c.name, len(got), err, len(c.want))
			continue
		}
		for i := range got {
			if got[i].InterventionID != c.want[i] {
				t.Errorf("%s: outcome %d = %s, want %s", c.name, i, got[i].InterventionID, c.want[i])
			}
		}
	}
}

func contractSettle(t *testing.T, s outcome.Store, g gate.Store) {
	ctx := context.Background()
	iv := Executed(t, g, "w1", Epoch)
	o := mustOpen(t, s, pending(iv, time.Minute))
	at := Epoch.Add(time.Minute)
	got, err := s.Settle(ctx, iv.ID, outcome.Settlement{Status: outcome.StatusUnknown, Reason: outcome.ReasonCheckedLate, At: at})
	wantAt := time.Date(2030, 1, 1, 12, 1, 0, 123456000, time.UTC)
	if err != nil || got.Status != outcome.StatusUnknown || got.Reason != outcome.ReasonCheckedLate || got.SettledAt == nil ||
		!got.SettledAt.Equal(wantAt) || got.SettledAt.Location() != time.UTC || got.Goal != o.Goal {
		t.Fatalf("Settle = %+v, %v; want unknown/checked_late at %v", got, err, wantAt)
	}
	again, err := s.Settle(ctx, iv.ID, outcome.Settlement{Status: outcome.StatusMet, At: at})
	if !errors.Is(err, outcome.ErrSettled) || again.Status != outcome.StatusUnknown || again.Reason != outcome.ReasonCheckedLate {
		t.Errorf("second Settle = %+v, %v; want ErrSettled with the stored row", again, err)
	}
	if stored, _ := s.Get(ctx, iv.ID); stored.Status != outcome.StatusUnknown {
		t.Errorf("outcome after a refused settle = %+v, want the first settlement", stored)
	}
	ng := Executed(t, g, "w2", Epoch)
	mustOpen(t, s, outcome.Outcome{InterventionID: ng.ID, Kind: KindName, Status: outcome.StatusNoGoal, ExecutedAt: Epoch, SettledAt: &at})
	if _, err := s.Settle(ctx, ng.ID, outcome.Settlement{Status: outcome.StatusMet, At: at}); !errors.Is(err, outcome.ErrSettled) {
		t.Errorf("Settle of a no_goal outcome = %v, want ErrSettled", err)
	}
}

func contractConcurrentSettle(t *testing.T, s outcome.Store, g gate.Store) {
	iv := Executed(t, g, "w1", Epoch)
	mustOpen(t, s, pending(iv, time.Minute))
	errs := make(chan error, 10)
	for range 10 {
		go func() {
			_, err := s.Settle(context.Background(), iv.ID, outcome.Settlement{Status: outcome.StatusMissed, At: Epoch})
			errs <- err
		}()
	}
	won := 0
	for range 10 {
		switch err := <-errs; {
		case err == nil:
			won++
		case !errors.Is(err, outcome.ErrSettled):
			t.Errorf("Settle = %v, want nil or ErrSettled", err)
		}
	}
	if won != 1 {
		t.Errorf("%d settles won, want 1", won)
	}
}

func contractUnknown(t *testing.T, s outcome.Store, _ gate.Store) {
	ctx := context.Background()
	if _, err := s.Settle(ctx, uuid.New(), outcome.Settlement{Status: outcome.StatusMet, At: Epoch}); !errors.Is(err, outcome.ErrNotFound) {
		t.Errorf("Settle unknown = %v, want ErrNotFound", err)
	}
	if _, err := s.Get(ctx, uuid.New()); !errors.Is(err, outcome.ErrNotFound) {
		t.Errorf("Get unknown = %v, want ErrNotFound", err)
	}
}

func contractList(t *testing.T, s outcome.Store, g gate.Store) {
	ctx := context.Background()
	ivs := []gate.Intervention{
		Executed(t, g, "w0", Epoch),
		Executed(t, g, "w1", Epoch.Add(time.Minute)),
		Executed(t, g, "w2", Epoch.Add(2*time.Minute)),
		Executed(t, g, "w3", Epoch.Add(2*time.Minute)), // same time as w2: stored later, listed first
	}
	o := make([]outcome.Outcome, len(ivs))
	for i, iv := range ivs {
		o[i] = mustOpen(t, s, pending(iv, time.Hour))
	}
	if _, err := s.Settle(ctx, ivs[1].ID, outcome.Settlement{Status: outcome.StatusMet, At: Epoch}); err != nil {
		t.Fatal(err)
	}
	w2 := gate.Subject{Kind: "widget", ID: "w2"}
	id := func(i int) uuid.UUID { return o[i].InterventionID }
	cases := []struct {
		name string
		f    outcome.Filter
		want []uuid.UUID
	}{
		{"all", outcome.Filter{}, []uuid.UUID{id(3), id(2), id(1), id(0)}},
		{"status", outcome.Filter{Status: outcome.StatusMet}, []uuid.UUID{id(1)}},
		{"pending with limit", outcome.Filter{Status: outcome.StatusPending, Limit: 2}, []uuid.UUID{id(3), id(2)}},
		{"kind", outcome.Filter{Kind: KindName, Limit: 1}, []uuid.UUID{id(3)}},
		{"other kind", outcome.Filter{Kind: "other"}, nil},
		{"subject", outcome.Filter{Subject: &w2}, []uuid.UUID{id(2)}},
		{"since keeps the boundary", outcome.Filter{Since: Epoch.Add(time.Minute)}, []uuid.UUID{id(3), id(2), id(1)}},
		{"until excludes the boundary", outcome.Filter{Until: Epoch.Add(2 * time.Minute)}, []uuid.UUID{id(1), id(0)}},
		{"since and until make a window", outcome.Filter{Since: Epoch.Add(time.Minute), Until: Epoch.Add(2 * time.Minute)}, []uuid.UUID{id(1)}},
	}
	for _, c := range cases {
		got, err := s.List(ctx, c.f)
		if err != nil || len(got) != len(c.want) {
			t.Errorf("%s: List = %d outcomes, %v; want %d", c.name, len(got), err, len(c.want))
			continue
		}
		for i := range got {
			if got[i].InterventionID != c.want[i] {
				t.Errorf("%s: outcome %d = %s, want %s", c.name, i, got[i].InterventionID, c.want[i])
			}
		}
	}
}

func contractListLimit(t *testing.T, s outcome.Store, g gate.Store) {
	ctx := context.Background()
	for i := range outcome.MaxList + 5 {
		mustOpen(t, s, pending(Executed(t, g, fmt.Sprint("w", i), Epoch.Add(time.Duration(i)*time.Second)), time.Hour))
	}
	for limit, want := range map[int]int{0: outcome.MaxList, -3: outcome.MaxList, 3: 3, outcome.MaxList + 1: outcome.MaxList} {
		got, err := s.List(ctx, outcome.Filter{Limit: limit})
		if err != nil || len(got) != want {
			t.Errorf("Limit %d: %d outcomes, %v; want %d", limit, len(got), err, want)
		}
	}
}

func contractCopies(t *testing.T, s outcome.Store, g gate.Store) {
	ctx := context.Background()
	iv := Executed(t, g, "w1", Epoch)
	o := pending(iv, time.Minute)
	saved := mustOpen(t, s, o)
	*saved.Deadline = Epoch.Add(time.Hour)
	*o.Deadline = Epoch.Add(time.Hour)
	got, _ := s.Get(ctx, iv.ID)
	*got.Deadline = Epoch.Add(time.Hour)
	listed, _ := s.List(ctx, outcome.Filter{})
	*listed[0].Deadline = Epoch.Add(time.Hour)
	due, _ := s.Due(ctx, Epoch.Add(2*time.Minute), 10)
	*due[0].Deadline = Epoch.Add(time.Hour)
	again, _ := s.Get(ctx, iv.ID)
	if !again.Deadline.Equal(time.Date(2030, 1, 1, 12, 1, 0, 123456000, time.UTC)) {
		t.Errorf("deadline = %v; a returned or passed-in pointer shares memory with the store", again.Deadline)
	}
}

func contractOpenInvalid(t *testing.T, s outcome.Store, g gate.Store) {
	ctx := context.Background()
	at := Epoch
	noDeadline := pending(Executed(t, g, "w1", Epoch), time.Minute)
	noDeadline.Deadline = nil
	settledPending := pending(Executed(t, g, "w2", Epoch), time.Minute)
	settledPending.SettledAt = &at
	unsettled := pending(Executed(t, g, "w3", Epoch), time.Minute)
	unsettled.Status = outcome.StatusMet
	for name, o := range map[string]outcome.Outcome{"pending without a deadline": noDeadline, "pending but settled": settledPending, "settled status without a settled time": unsettled} {
		if _, err := s.Open(ctx, o); !errors.Is(err, gate.ErrInvalid) {
			t.Errorf("Open %s = %v, want gate.ErrInvalid", name, err)
		}
	}
	if got, _ := s.List(ctx, outcome.Filter{}); len(got) != 0 {
		t.Errorf("outcomes stored = %d, want none", len(got))
	}
}

func contractReadFailures(t *testing.T, s outcome.Store, g gate.Store) {
	ctx := context.Background()
	iv := Executed(t, g, "w1", Epoch)
	mustOpen(t, s, pending(iv, time.Minute))
	for range 2 {
		if err := s.RecordReadFailure(ctx, iv.ID); err != nil {
			t.Fatalf("RecordReadFailure: %v", err)
		}
	}
	if got, _ := s.Get(ctx, iv.ID); got.ReadFailures != 2 {
		t.Errorf("ReadFailures = %d, want 2", got.ReadFailures)
	}
	due, _ := s.Due(ctx, Epoch.Add(time.Hour), 10)
	if len(due) != 1 || due[0].ReadFailures != 2 {
		t.Errorf("Due = %+v, want the outcome with 2 read failures", due)
	}
	if _, err := s.Settle(ctx, iv.ID, outcome.Settlement{Status: outcome.StatusMet, At: Epoch}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordReadFailure(ctx, iv.ID); !errors.Is(err, outcome.ErrSettled) {
		t.Errorf("RecordReadFailure on a settled outcome = %v, want ErrSettled", err)
	}
	if err := s.RecordReadFailure(ctx, uuid.New()); !errors.Is(err, outcome.ErrNotFound) {
		t.Errorf("RecordReadFailure unknown = %v, want ErrNotFound", err)
	}
}
