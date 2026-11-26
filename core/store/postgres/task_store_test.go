package postgres_test

import (
	"testing"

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
