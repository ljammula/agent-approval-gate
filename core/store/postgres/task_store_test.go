package postgres_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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
	"github.com/ljammula/agent-approval-gate/core/store/postgres"
	"github.com/ljammula/agent-approval-gate/core/store/postgres/dbtest"
)

func TestTaskStoreMeetsContract(t *testing.T) {
	routertest.RunTaskStoreContract(t, func(t *testing.T) router.TaskStore {
		return postgres.NewTaskStore(dbtest.NewPool(t))
	})
}

func TestReportStoreMeetsContract(t *testing.T) {
	reporttest.RunStoreContract(t, func(t *testing.T) (report.Store, router.TaskStore) {
		pool := dbtest.NewPool(t)
		return postgres.NewReportStore(pool), postgres.NewTaskStore(pool)
	})
}

func TestClaimStoresALoneSurrogatePayload(t *testing.T) {
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	alert := router.AlertRef{
		Kind: "stuck", Subject: gate.Subject{Kind: "widget", ID: "w1"}, Payload: []byte(`{"note":"\ud800"}`), OpenedAt: at,
	}
	r, err := router.New(postgres.NewTaskStore(dbtest.NewPool(t)), routertest.NewFakeAlerts(alert), gatetest.NewFixedClock(at),
		router.Registry{Owners: map[string][]string{"a1": {"stuck"}}}, 0)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	task, err := r.Claim(context.Background(), gate.Principal{ID: "a1", Role: gate.RoleAgent}, "a1")
	if err != nil || task == nil || string(task.Payload) != "{\"note\":\"\ufffd\"}" {
		t.Errorf("Claim = %+v, %v; want the task with the payload {\"note\":\"\\ufffd\"} as U+FFFD", task, err)
	}
}

func TestClaimTaskRefusedRowsAreUnstorable(t *testing.T) {
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	lim := router.ClaimLimits{DedupeSince: at.Add(-time.Minute), BudgetSince: at.Add(-time.Hour), Budget: 10}
	cases := []struct{ name, subjectID string }{
		{"NUL byte (22021)", "a\x00b"},
		{"index row too large (54000)", incompressible(20)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := postgres.NewTaskStore(dbtest.NewPool(t))
			tk := router.Task{ID: uuid.New(), Agent: "a1", Kind: "stuck", Subject: gate.Subject{Kind: "widget", ID: c.subjectID}, Payload: []byte("null"), ClaimedAt: at}
			if _, err := s.ClaimTask(context.Background(), tk, lim); !errors.Is(err, router.ErrUnstorableTask) {
				t.Errorf("ClaimTask = %v, want ErrUnstorableTask", err)
			}
		})
	}
}

// incompressible is n sha256 digests in hex, too random for TOAST to shrink under an index limit.
func incompressible(n int) string {
	var b strings.Builder
	sum := sha256.Sum256(nil)
	for range n * 100 {
		sum = sha256.Sum256(sum[:])
		b.WriteString(hex.EncodeToString(sum[:]))
	}
	return b.String()
}
