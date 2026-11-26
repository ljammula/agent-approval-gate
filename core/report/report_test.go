package report_test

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
	"github.com/ljammula/agent-approval-gate/core/report"
	"github.com/ljammula/agent-approval-gate/core/report/reporttest"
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
	reports *report.Reports
	clock   *gatetest.FixedClock
	task    router.Task
}

// newRig has one task of a1 about widget w1.
func newRig(t *testing.T) rig {
	t.Helper()
	tasks := routertest.NewMemTaskStore()
	g := rig{clock: gatetest.NewFixedClock(start)}
	g.reports = report.New(tasks, reporttest.NewMemStore(tasks), g.clock)
	g.task = router.Task{ID: uuid.New(), Agent: "a1", Kind: "k", Subject: gate.Subject{Kind: "widget", ID: "w1"}, ClaimedAt: start}
	lim := router.ClaimLimits{DedupeSince: start.Add(-time.Minute), BudgetSince: start.Add(-time.Hour), Budget: 100}
	if res, err := tasks.ClaimTask(context.Background(), g.task, lim); err != nil || res != router.Claimed {
		t.Fatalf("ClaimTask = %v, %v", res, err)
	}
	return g
}

func (g rig) submit(by gate.Principal, title, body string, evidence ...string) (report.Report, error) {
	return g.reports.Submit(context.Background(), by, g.task.ID, title, body, evidence)
}

func TestTheTaskAgentSubmitsOneReport(t *testing.T) {
	g := newRig(t)
	got, err := g.submit(agentA, "Title", "Body", "e1", "e2")
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if got.TaskID != g.task.ID || got.Agent != "a1" || got.Subject != g.task.Subject || got.Title != "Title" || got.Body != "Body" ||
		fmt.Sprint(got.Evidence) != "[e1 e2]" || !got.CreatedAt.Equal(start) || got.AckedAt != nil || got.ID == uuid.Nil {
		t.Errorf("report = %+v", got)
	}
	g.clock.Advance(time.Minute)
	again, err := g.submit(agentA, "Other", "Other body", "x")
	if err != nil || again.ID != got.ID || again.Title != "Title" {
		t.Errorf("second Submit = %+v, %v; want the first report", again, err)
	}
	if byID, err := g.reports.Get(context.Background(), got.ID); err != nil || byID.ID != got.ID {
		t.Errorf("Get = %+v, %v", byID, err)
	}
	if _, err := g.reports.Get(context.Background(), uuid.New()); !errors.Is(err, report.ErrReportNotFound) {
		t.Errorf("Get unknown = %v, want ErrReportNotFound", err)
	}
}

func TestOnlyTheTaskAgentSubmitsAndTheTaskMustExist(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	if _, err := g.submit(agentB, "T", "B", "e"); !errors.Is(err, router.ErrNotThisAgent) {
		t.Errorf("another agent = %v, want ErrNotThisAgent", err)
	}
	if _, err := g.submit(person, "T", "B", "e"); !errors.Is(err, router.ErrNotThisAgent) {
		t.Errorf("person = %v, want ErrNotThisAgent", err)
	}
	if _, err := g.submit(gate.Principal{}, "T", "B", "e"); !errors.Is(err, gate.ErrNoPrincipal) {
		t.Errorf("empty principal = %v, want ErrNoPrincipal", err)
	}
	if _, err := g.reports.Submit(ctx, agentA, uuid.New(), "T", "B", []string{"e"}); !errors.Is(err, router.ErrTaskNotFound) {
		t.Errorf("unknown task = %v, want ErrTaskNotFound", err)
	}
	if got, _ := g.reports.List(ctx, report.Filter{}); len(got) != 0 {
		t.Errorf("refused submits stored %d reports", len(got))
	}
}

func TestAReportOutOfBoundsIsInvalid(t *testing.T) {
	cases := map[string]struct {
		title, body string
		evidence    []string
	}{
		"empty title":         {"", "b", []string{"e"}},
		"blank title":         {"  ", "b", []string{"e"}},
		"long title":          {strings.Repeat("x", 121), "b", []string{"e"}},
		"empty body":          {"t", "", []string{"e"}},
		"long body":           {"t", strings.Repeat("x", 8001), []string{"e"}},
		"no evidence":         {"t", "b", nil},
		"too much evidence":   {"t", "b", make([]string, 11)},
		"empty evidence item": {"t", "b", []string{"e", ""}},
		"long evidence item":  {"t", "b", []string{strings.Repeat("x", 301)}},
		"NUL in title":        {"a\x00b", "b", []string{"e"}},
		"bad UTF-8 in body":   {"t", "a\xffb", []string{"e"}},
		"NUL in evidence":     {"t", "b", []string{"a\x00"}},
	}
	for name, c := range cases {
		g := newRig(t)
		if _, err := g.submit(agentA, c.title, c.body, c.evidence...); !errors.Is(err, gate.ErrInvalid) {
			t.Errorf("%s: Submit = %v, want ErrInvalid", name, err)
		}
	}
	g := newRig(t)
	ev := make([]string, 10)
	for i := range ev {
		ev[i] = strings.Repeat("é", 300)
	}
	if _, err := g.submit(agentA, strings.Repeat("é", 120), strings.Repeat("é", 8000), ev...); err != nil {
		t.Errorf("report at every limit = %v, want nil", err)
	}
}

func TestAPersonAcksAReportOnce(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	r, _ := g.submit(agentA, "T", "B", "e")
	if _, err := g.reports.Ack(ctx, agentA, r.ID, ""); !errors.Is(err, gate.ErrAgentDecider) {
		t.Errorf("agent ack = %v, want ErrAgentDecider", err)
	}
	if _, err := g.reports.Ack(ctx, gate.Principal{Role: gate.RolePerson}, r.ID, ""); !errors.Is(err, gate.ErrNoPrincipal) {
		t.Errorf("empty id ack = %v, want ErrNoPrincipal", err)
	}
	if _, err := g.reports.Ack(ctx, person, r.ID, strings.Repeat("x", 1001)); !errors.Is(err, gate.ErrInvalid) {
		t.Errorf("long note = %v, want ErrInvalid", err)
	}
	if _, err := g.reports.Ack(ctx, person, r.ID, "a\x00"); !errors.Is(err, gate.ErrInvalid) {
		t.Errorf("NUL note = %v, want ErrInvalid", err)
	}
	if _, err := g.reports.Ack(ctx, person, uuid.New(), ""); !errors.Is(err, report.ErrReportNotFound) {
		t.Errorf("unknown report = %v, want ErrReportNotFound", err)
	}
	g.clock.Advance(time.Hour)
	got, err := g.reports.Ack(ctx, person, r.ID, "  read  ")
	if err != nil || got.AckedBy != "p1" || got.AckNote != "read" || got.AckedAt == nil || !got.AckedAt.Equal(start.Add(time.Hour)) {
		t.Fatalf("Ack = %+v, %v; want acked by p1 with note read", got, err)
	}
	if _, err := g.reports.Ack(ctx, gate.Principal{ID: "p2", Role: gate.RolePerson}, r.ID, ""); !errors.Is(err, report.ErrAlreadyAcked) {
		t.Errorf("second ack = %v, want ErrAlreadyAcked", err)
	}
}

func TestListIsNewestFirstFiltersAndCapsTheLimit(t *testing.T) {
	tasks := routertest.NewMemTaskStore()
	clk := gatetest.NewFixedClock(start)
	reports := report.New(tasks, reporttest.NewMemStore(tasks), clk)
	ctx := context.Background()
	var ids []uuid.UUID
	for i := range 205 {
		agent := "a1"
		if i%5 == 0 {
			agent = "a2"
		}
		tk := router.Task{ID: uuid.New(), Agent: agent, Kind: "k", Subject: gate.Subject{Kind: "widget", ID: fmt.Sprint("w", i)}, ClaimedAt: clk.Now()}
		lim := router.ClaimLimits{DedupeSince: start.Add(-time.Minute), BudgetSince: start.Add(-time.Hour), Budget: 1000}
		if _, err := tasks.ClaimTask(ctx, tk, lim); err != nil {
			t.Fatal(err)
		}
		r, err := reports.Submit(ctx, gate.Principal{ID: agent, Role: gate.RoleAgent}, tk.ID, "t", "b", []string{"e"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
		clk.Advance(time.Second)
	}
	all, err := reports.List(ctx, report.Filter{})
	if err != nil || len(all) != 200 || all[0].ID != ids[204] || all[199].ID != ids[5] {
		t.Fatalf("List = %d reports, %v; want the newest 200", len(all), err)
	}
	if got, _ := reports.List(ctx, report.Filter{Limit: 500}); len(got) != 200 {
		t.Errorf("List with limit 500 = %d, want 200", len(got))
	}
	if got, _ := reports.List(ctx, report.Filter{Limit: 3}); len(got) != 3 || got[2].ID != ids[202] {
		t.Errorf("List with limit 3 = %d reports", len(got))
	}
	mine, _ := reports.List(ctx, report.Filter{Agent: "a2", Limit: 2})
	if len(mine) != 2 || mine[0].ID != ids[200] || mine[1].ID != ids[195] {
		t.Errorf("List for a2 = %+v", mine)
	}
	if _, err := reports.Ack(ctx, person, ids[200], ""); err != nil {
		t.Fatal(err)
	}
	yes, no := true, false
	if got, _ := reports.List(ctx, report.Filter{Acked: &yes}); len(got) != 1 || got[0].ID != ids[200] {
		t.Errorf("List acked = %+v", got)
	}
	if got, _ := reports.List(ctx, report.Filter{Acked: &no, Agent: "a2", Limit: 1}); len(got) != 1 || got[0].ID != ids[195] {
		t.Errorf("List a2 not acked = %+v", got)
	}
}

func TestMemStoreMeetsContract(t *testing.T) {
	reporttest.RunStoreContract(t, func(*testing.T) (report.Store, router.TaskStore) {
		tasks := routertest.NewMemTaskStore()
		return reporttest.NewMemStore(tasks), tasks
	})
}
