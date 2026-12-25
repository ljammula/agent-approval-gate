package reporttest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/report"
	"github.com/ljammula/agent-approval-gate/core/router"
)

var epoch = time.Date(2030, 1, 1, 12, 0, 0, 123456789, time.UTC)

// RunStoreContract checks the behaviours every report.Store must have. newStore returns an empty
// store for each call, with the task store it checks reports against.
func RunStoreContract(t *testing.T, newStore func(t *testing.T) (report.Store, router.TaskStore)) {
	t.Helper()
	cases := []struct {
		name string
		run  func(t *testing.T, s report.Store, tasks router.TaskStore)
	}{
		{"save and get", contractSaveGet},
		{"one report per task", contractOnePerTask},
		{"save for an unknown task", contractUnknownTask},
		{"save under concurrency keeps one", contractConcurrentSave},
		{"get unknown", contractGetUnknown},
		{"ack once", contractAck},
		{"ack under concurrency has one winner", contractConcurrentAck},
		{"list newest first with filters", contractList},
		{"list limit", contractListLimit},
		{"list before visits each report once", contractListBefore},
		{"list before combines with filters", contractBeforeFilters},
		{"acking the cursor keeps the place", contractAckCursor},
		{"list before unknown", contractUnknownBefore},
		{"returned values are copies", contractCopies},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, tasks := newStore(t)
			c.run(t, s, tasks)
		})
	}
}

// newTask claims a task of agent about widget id.
func newTask(t *testing.T, tasks router.TaskStore, agent, id string) router.Task {
	t.Helper()
	tk := router.Task{ID: uuid.New(), Agent: agent, Kind: "k", Subject: gate.Subject{Kind: "widget", ID: id}, Payload: []byte("null"), ClaimedAt: epoch}
	lim := router.ClaimLimits{DedupeSince: epoch.Add(-time.Minute), BudgetSince: epoch.Add(-time.Hour), Budget: 1000}
	if res, err := tasks.ClaimTask(context.Background(), tk, lim); err != nil || res != router.Claimed {
		t.Fatalf("ClaimTask = %v, %v", res, err)
	}
	return tk
}

// draft is a report for tk created offset minutes after the epoch.
func draft(tk router.Task, offset int) report.Report {
	return report.Report{
		ID: uuid.New(), TaskID: tk.ID, Agent: tk.Agent, Subject: tk.Subject, Title: "t", Body: "b",
		Evidence: []string{"e1", "e2"}, CreatedAt: epoch.Add(time.Duration(offset) * time.Minute),
	}
}

func mustSave(t *testing.T, s report.Store, r report.Report) report.Report {
	t.Helper()
	got, err := s.SaveReport(context.Background(), r)
	if err != nil {
		t.Fatalf("SaveReport: %v", err)
	}
	return got
}

func contractSaveGet(t *testing.T, s report.Store, tasks router.TaskStore) {
	tk := newTask(t, tasks, "a1", "w1")
	r := draft(tk, 0)
	saved := mustSave(t, s, r)
	got, err := s.GetReport(context.Background(), r.ID)
	if err != nil {
		t.Fatalf("GetReport: %v", err)
	}
	for _, have := range []report.Report{saved, got} {
		if have.ID != r.ID || have.TaskID != tk.ID || have.Agent != "a1" || have.Subject != tk.Subject || have.Title != "t" ||
			have.Body != "b" || fmt.Sprint(have.Evidence) != "[e1 e2]" || have.AckedBy != "" || have.AckNote != "" || have.AckedAt != nil {
			t.Errorf("report = %+v, want the one saved", have)
		}
	}
	want := time.Date(2030, 1, 1, 12, 0, 0, 123456000, time.UTC)
	if !got.CreatedAt.Equal(want) || got.CreatedAt.Location() != time.UTC {
		t.Errorf("CreatedAt = %v (%v), want %v in UTC", got.CreatedAt, got.CreatedAt.Location(), want)
	}
}

func contractOnePerTask(t *testing.T, s report.Store, tasks router.TaskStore) {
	tk := newTask(t, tasks, "a1", "w1")
	first := mustSave(t, s, draft(tk, 0))
	second := draft(tk, 1)
	second.Title = "second"
	if got := mustSave(t, s, second); got.ID != first.ID || got.Title != "t" {
		t.Errorf("second SaveReport = %+v, want the first report", got)
	}
	if got, _ := s.ListReports(context.Background(), report.Filter{}); len(got) != 1 {
		t.Errorf("reports stored = %d, want 1", len(got))
	}
}

func contractUnknownTask(t *testing.T, s report.Store, _ router.TaskStore) {
	ghost := router.Task{ID: uuid.New(), Agent: "a1", Subject: gate.Subject{Kind: "widget", ID: "w1"}}
	if _, err := s.SaveReport(context.Background(), draft(ghost, 0)); !errors.Is(err, router.ErrTaskNotFound) {
		t.Errorf("SaveReport for an unknown task = %v, want ErrTaskNotFound", err)
	}
}

func contractConcurrentSave(t *testing.T, s report.Store, tasks router.TaskStore) {
	tk := newTask(t, tasks, "a1", "w1")
	ids := make(chan uuid.UUID, 10)
	for i := range 10 {
		go func() {
			got, err := s.SaveReport(context.Background(), draft(tk, i))
			if err != nil {
				t.Errorf("SaveReport: %v", err)
			}
			ids <- got.ID
		}()
	}
	seen := map[uuid.UUID]bool{}
	for range 10 {
		seen[<-ids] = true
	}
	if len(seen) != 1 {
		t.Errorf("10 concurrent saves for one task returned %d different reports, want 1", len(seen))
	}
}

func contractGetUnknown(t *testing.T, s report.Store, _ router.TaskStore) {
	if _, err := s.GetReport(context.Background(), uuid.New()); !errors.Is(err, report.ErrReportNotFound) {
		t.Errorf("GetReport unknown = %v, want ErrReportNotFound", err)
	}
}

func contractAck(t *testing.T, s report.Store, tasks router.TaskStore) {
	ctx := context.Background()
	r := mustSave(t, s, draft(newTask(t, tasks, "a1", "w1"), 0))
	at := epoch.Add(time.Hour)
	got, err := s.AckReport(ctx, r.ID, "p1", "seen", at)
	wantAt := time.Date(2030, 1, 1, 13, 0, 0, 123456000, time.UTC)
	if err != nil || got.AckedBy != "p1" || got.AckNote != "seen" || got.AckedAt == nil || !got.AckedAt.Equal(wantAt) || got.AckedAt.Location() != time.UTC {
		t.Fatalf("AckReport = %+v, %v; want acked by p1 at %v", got, err, wantAt)
	}
	if _, err := s.AckReport(ctx, r.ID, "p2", "", at); !errors.Is(err, report.ErrAlreadyAcked) {
		t.Errorf("second AckReport = %v, want ErrAlreadyAcked", err)
	}
	if again, _ := s.GetReport(ctx, r.ID); again.AckedBy != "p1" || again.AckNote != "seen" {
		t.Errorf("report after a refused ack = %+v, want the first ack", again)
	}
	if _, err := s.AckReport(ctx, uuid.New(), "p1", "", at); !errors.Is(err, report.ErrReportNotFound) {
		t.Errorf("AckReport unknown = %v, want ErrReportNotFound", err)
	}
}

func contractConcurrentAck(t *testing.T, s report.Store, tasks router.TaskStore) {
	r := mustSave(t, s, draft(newTask(t, tasks, "a1", "w1"), 0))
	errs := make(chan error, 10)
	for i := range 10 {
		go func() {
			_, err := s.AckReport(context.Background(), r.ID, fmt.Sprint("p", i), "", epoch)
			errs <- err
		}()
	}
	won := 0
	for range 10 {
		switch err := <-errs; {
		case err == nil:
			won++
		case !errors.Is(err, report.ErrAlreadyAcked):
			t.Errorf("AckReport = %v, want nil or ErrAlreadyAcked", err)
		}
	}
	if won != 1 {
		t.Errorf("%d acks won, want 1", won)
	}
}

func contractList(t *testing.T, s report.Store, tasks router.TaskStore) {
	ctx := context.Background()
	r0 := mustSave(t, s, draft(newTask(t, tasks, "a1", "w0"), 0))
	r1 := mustSave(t, s, draft(newTask(t, tasks, "a2", "w1"), 1))
	r2 := mustSave(t, s, draft(newTask(t, tasks, "a1", "w2"), 2))
	r3 := mustSave(t, s, draft(newTask(t, tasks, "a1", "w3"), 2)) // same time as r2: saved later, listed first
	if _, err := s.AckReport(ctx, r1.ID, "p1", "", epoch); err != nil {
		t.Fatal(err)
	}
	yes, no := true, false
	cases := []struct {
		name string
		f    report.Filter
		want []uuid.UUID
	}{
		{"all", report.Filter{}, []uuid.UUID{r3.ID, r2.ID, r1.ID, r0.ID}},
		{"agent", report.Filter{Agent: "a1"}, []uuid.UUID{r3.ID, r2.ID, r0.ID}},
		{"acked", report.Filter{Acked: &yes}, []uuid.UUID{r1.ID}},
		{"not acked", report.Filter{Acked: &no}, []uuid.UUID{r3.ID, r2.ID, r0.ID}},
		{"agent and not acked with limit", report.Filter{Agent: "a1", Acked: &no, Limit: 2}, []uuid.UUID{r3.ID, r2.ID}},
		{"nobody", report.Filter{Agent: "a9"}, nil},
	}
	for _, c := range cases {
		got, err := s.ListReports(ctx, c.f)
		if err != nil || len(got) != len(c.want) {
			t.Errorf("%s: ListReports = %d reports, %v; want %d", c.name, len(got), err, len(c.want))
			continue
		}
		for i := range got {
			if got[i].ID != c.want[i] {
				t.Errorf("%s: report %d = %s, want %s", c.name, i, got[i].ID, c.want[i])
			}
		}
	}
}

func contractListLimit(t *testing.T, s report.Store, tasks router.TaskStore) {
	ctx := context.Background()
	var ids []uuid.UUID
	for i := range report.MaxList + 5 {
		ids = append(ids, mustSave(t, s, draft(newTask(t, tasks, "a1", fmt.Sprint("w", i)), i)).ID)
	}
	for limit, want := range map[int]int{0: report.MaxList, -3: report.MaxList, 3: 3, report.MaxList + 1: report.MaxList} {
		got, err := s.ListReports(ctx, report.Filter{Limit: limit})
		if err != nil || len(got) != want {
			t.Errorf("Limit %d: %d reports, %v; want %d", limit, len(got), err, want)
		}
	}
	slices.Reverse(ids)
	if got := walk(t, s, report.Filter{}, nil); !slices.Equal(got, ids) {
		t.Errorf("walk with no limit = %d reports, want all %d, newest first", len(got), len(ids))
	}
}

// walk lists f page by page, each from the last id of the one before, until an empty page. It
// returns the ids it saw. between, unless nil, runs after each page with that page's last id. A
// cursor that comes back fails the test, so there are never more pages than reports.
func walk(t *testing.T, s report.Store, f report.Filter, between func(last uuid.UUID)) []uuid.UUID {
	t.Helper()
	var seen []uuid.UUID
	for {
		page, err := s.ListReports(context.Background(), f)
		if err != nil {
			t.Fatalf("ListReports before %v: %v", f.Before, err)
		}
		if len(page) == 0 {
			return seen
		}
		last := page[len(page)-1].ID
		if slices.Contains(seen, last) {
			t.Fatalf("ListReports before %v ends at %v again", f.Before, last)
		}
		for _, r := range page {
			seen = append(seen, r.ID)
		}
		if between != nil {
			between(last)
		}
		f.Before = &last
	}
}

// saveTied stores five reports, the middle three created at the same time, and returns their ids
// as a list shows them.
func saveTied(t *testing.T, s report.Store, tasks router.TaskStore) []uuid.UUID {
	t.Helper()
	var ids []uuid.UUID
	for i, offset := range []int{2, 1, 1, 1, 0} {
		ids = append(ids, mustSave(t, s, draft(newTask(t, tasks, "a1", fmt.Sprint("w", i)), offset)).ID)
	}
	return []uuid.UUID{ids[0], ids[3], ids[2], ids[1], ids[4]}
}

func contractListBefore(t *testing.T, s report.Store, tasks router.TaskStore) {
	want := saveTied(t, s, tasks)
	for _, limit := range []int{1, 2} {
		if got := walk(t, s, report.Filter{Limit: limit}, nil); !slices.Equal(got, want) {
			t.Errorf("Limit %d: walk = %v, want %v", limit, got, want)
		}
	}
}

func contractBeforeFilters(t *testing.T, s report.Store, tasks router.TaskStore) {
	add := func(agent, id string, offset int, acked bool) uuid.UUID {
		r := mustSave(t, s, draft(newTask(t, tasks, agent, id), offset))
		if acked {
			if _, err := s.AckReport(context.Background(), r.ID, "p1", "", epoch); err != nil {
				t.Fatal(err)
			}
		}
		return r.ID
	}
	yes, no := true, false
	// Oldest first; of those that share a time, the last one saved is listed first.
	r0 := add("a1", "w0", 0, no)
	r1 := add("a1", "w1", 0, yes)
	r2 := add("a1", "w2", 1, yes)
	r3 := add("a1", "w3", 1, no)
	r4 := add("a2", "w4", 1, no)
	r5 := add("a1", "w5", 1, yes)
	r6 := add("a1", "w6", 2, no)
	r7 := add("a2", "w7", 2, yes)
	cases := []struct {
		name string
		f    report.Filter
		want []uuid.UUID
	}{
		{"agent", report.Filter{Agent: "a1"}, []uuid.UUID{r6, r5, r3, r2, r1, r0}},
		{"acked", report.Filter{Acked: &yes}, []uuid.UUID{r7, r5, r2, r1}},
		{"not acked", report.Filter{Acked: &no}, []uuid.UUID{r6, r4, r3, r0}},
		{"agent and acked", report.Filter{Agent: "a1", Acked: &yes}, []uuid.UUID{r5, r2, r1}},
		{"agent and not acked", report.Filter{Agent: "a1", Acked: &no}, []uuid.UUID{r6, r3, r0}},
		{"from a report the filter excludes", report.Filter{Before: &r4, Agent: "a1", Acked: &yes}, []uuid.UUID{r2, r1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.f.Limit = 2
			if got := walk(t, s, c.f, nil); !slices.Equal(got, c.want) {
				t.Errorf("walk = %v, want %v", got, c.want)
			}
		})
	}
}

func contractAckCursor(t *testing.T, s report.Store, tasks router.TaskStore) {
	want := saveTied(t, s, tasks)
	acked := false
	// A limit of 1 would acknowledge every report seen, and hide a store that ignores Before.
	got := walk(t, s, report.Filter{Acked: &acked, Limit: 2}, func(last uuid.UUID) {
		if _, err := s.AckReport(context.Background(), last, "p1", "", epoch); err != nil {
			t.Fatal(err)
		}
	})
	if !slices.Equal(got, want) {
		t.Errorf("walk = %v, want %v", got, want)
	}
}

func contractUnknownBefore(t *testing.T, s report.Store, _ router.TaskStore) {
	for _, id := range []uuid.UUID{uuid.New(), uuid.Nil} {
		if _, err := s.ListReports(context.Background(), report.Filter{Before: &id}); !errors.Is(err, gate.ErrUnknownBefore) {
			t.Errorf("ListReports before %v = %v, want ErrUnknownBefore", id, err)
		}
	}
}

func contractCopies(t *testing.T, s report.Store, tasks router.TaskStore) {
	ctx := context.Background()
	r := draft(newTask(t, tasks, "a1", "w1"), 0)
	saved := mustSave(t, s, r)
	saved.Evidence[0] = "changed"
	r.Evidence[1] = "changed"
	got, _ := s.GetReport(ctx, r.ID)
	got.Evidence[0] = "changed"
	listed, _ := s.ListReports(ctx, report.Filter{})
	listed[0].Evidence[1] = "changed"
	again, _ := s.GetReport(ctx, r.ID)
	if fmt.Sprint(again.Evidence) != "[e1 e2]" {
		t.Errorf("evidence = %v; a returned or passed-in slice shares memory with the store", again.Evidence)
	}
}
