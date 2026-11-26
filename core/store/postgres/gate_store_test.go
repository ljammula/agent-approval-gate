package postgres_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
	"github.com/ljammula/agent-approval-gate/core/store/postgres"
	"github.com/ljammula/agent-approval-gate/core/store/postgres/dbtest"
)

func TestGateStoreMeetsContract(t *testing.T) {
	gatetest.RunStoreContract(t, func(t *testing.T) gate.Store {
		return postgres.NewGateStore(dbtest.NewPool(t))
	})
}

func TestMigrateTwiceThenDownUp(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPool(t)
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	tables := func() int {
		var n int
		err := db.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.tables
WHERE table_schema = current_schema() AND table_name = 'interventions'`).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := postgres.Migrate(ctx, db); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if got := tables(); got != 1 {
		t.Fatalf("interventions tables after second Migrate = %d, want 1", got)
	}
	if err := postgres.Rollback(ctx, db); err != nil {
		t.Fatal(err)
	}
	if got := tables(); got != 0 {
		t.Fatalf("interventions tables after Rollback = %d, want 0", got)
	}
	if err := postgres.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if got := tables(); got != 1 {
		t.Fatalf("interventions tables after Down then Up = %d, want 1", got)
	}
}
