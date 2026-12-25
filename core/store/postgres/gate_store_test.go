package postgres_test

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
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
WHERE table_schema = current_schema() AND table_name IN ('interventions', 'outcomes')`).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := postgres.Migrate(ctx, db); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if got := tables(); got != 2 {
		t.Fatalf("interventions and outcomes tables after second Migrate = %d, want 2", got)
	}
	if err := postgres.Rollback(ctx, db); err != nil {
		t.Fatal(err)
	}
	if got := tables(); got != 0 {
		t.Fatalf("interventions and outcomes tables after Rollback = %d, want 0", got)
	}
	if err := postgres.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if got := tables(); got != 2 {
		t.Fatalf("interventions and outcomes tables after Down then Up = %d, want 2", got)
	}
}

// Replicas that start together migrate the same empty schema at once: the advisory lock makes
// one wait for the other, so both succeed.
func TestConcurrentMigrateSucceeds(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPool(t)
	setup := stdlib.OpenDBFromPool(pool)
	defer setup.Close()
	if err := postgres.Rollback(ctx, setup); err != nil {
		t.Fatal(err)
	}
	const replicas = 4
	errs := make(chan error, replicas)
	var wg sync.WaitGroup
	for range replicas {
		wg.Go(func() {
			db := stdlib.OpenDBFromPool(pool)
			defer db.Close()
			errs <- postgres.Migrate(ctx, db)
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("concurrent Migrate: %v", err)
		}
	}
}

// A row inserted without request_hash, as the version before it does, reads back with none.
func TestRowWithoutRequestHashReadsBackEmpty(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPool(t)
	id := uuid.New()
	_, err := pool.Exec(ctx, `INSERT INTO interventions (id, kind, subject_kind, subject_id, reason, evidence, expect, args, status,
	proposed_by, client_key, decided_by, decision_note, outcome, created_at, expires_at)
VALUES ($1, 'reset', 'widget', 'w1', '', '{}', 'null', 'null', 'pending_approval', 'a1', 'k', '', '', '', now(), now())`, id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := postgres.NewGateStore(pool).Get(ctx, id)
	if err != nil || got.RequestHash != "" {
		t.Errorf("got hash %q, err %v; want none", got.RequestHash, err)
	}
}

// The row keeps what was proposed beside what ran; the store reads back what ran, even when that is
// no arguments at all.
func TestCompleteKeepsTheProposedArgs(t *testing.T) {
	for name, ran := range map[string]map[string]any{"other args": {"n": 2.0}, "no args": nil} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			pool := dbtest.NewPool(t)
			seedLedger(t, pool)
			store := postgres.NewGateStore(pool)
			id := uuid.MustParse("00000000-0000-0000-0000-000000000001")
			if err := store.Claim(ctx, id, "p1", "", time.Now(), uuid.New()); err != nil {
				t.Fatal(err)
			}
			done, err := store.Complete(ctx, id, gate.Completion{Status: gate.StatusExecuted, At: time.Now(), Args: ran})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(done.Args, ran) {
				t.Errorf("Args read back = %v, want %v", done.Args, ran)
			}
			var proposed string
			if err := pool.QueryRow(ctx, "SELECT args::text FROM interventions").Scan(&proposed); err != nil {
				t.Fatal(err)
			}
			if proposed != `{"n": 1}` {
				t.Errorf("args = %s, want the proposed ones", proposed)
			}
		})
	}
}
