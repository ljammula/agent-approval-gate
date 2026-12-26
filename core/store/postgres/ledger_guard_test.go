package postgres_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ljammula/agent-approval-gate/core/store/postgres"
	"github.com/ljammula/agent-approval-gate/core/store/postgres/dbtest"
)

// The guard is for a person at a SQL prompt, so these tests use plain SQL and not the stores.

func TestLedgerRowsCannotBeRemoved(t *testing.T) {
	pool := dbtest.NewPool(t)
	seedLedger(t, pool)
	tables := []string{"interventions", "tasks", "reports", "outcomes"}
	for _, table := range tables {
		for _, sql := range []string{
			"DELETE FROM " + table,
			"DELETE FROM " + table + " WHERE false",
			// Without CASCADE, Postgres itself refuses a referenced table before any trigger fires.
			"TRUNCATE " + table + " CASCADE",
		} {
			t.Run(sql, func(t *testing.T) {
				wantRefused(t, pool, sql, table, "ledger rows are never removed")
			})
		}
	}
	for _, table := range tables {
		var n int
		if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("%s has %d rows after the refusals, want 1", table, n)
		}
	}
}

// Each case changes a column that was open until the row was finished, so only the finished rule can
// refuse it.
func TestFinishedLedgerRowsCannotBeUpdated(t *testing.T) {
	type finished struct{ table, finish, change string }
	cases := []finished{
		{"tasks", "finished_at = now()", "note = 'other'"},
		{"reports", "acked_at = now()", "ack_note = 'other'"},
	}
	for _, status := range []string{"executed", "refused", "rejected", "expired", "denied", "failed"} {
		cases = append(cases, finished{"interventions", "status = '" + status + "'", "decision_note = 'other'"})
	}
	for _, status := range []string{"met", "missed", "unknown", "no_goal"} {
		cases = append(cases, finished{"outcomes", "status = '" + status + "', settled_at = now()", "reason = 'other'"})
	}
	for _, c := range cases {
		t.Run(c.table+" "+c.finish, func(t *testing.T) {
			pool := dbtest.NewPool(t) // a finished row cannot be reset, so each case needs its own
			seedLedger(t, pool)
			if _, err := pool.Exec(context.Background(), "UPDATE "+c.table+" SET "+c.finish); err != nil {
				t.Fatalf("finish the row: %v", err)
			}
			wantRefused(t, pool, "UPDATE "+c.table+" SET "+c.change, c.table, "the row is finished")
		})
	}
}

// Each case changes one column, so it fails if the trigger stops comparing that column.
func TestUnfinishedLedgerRowsKeepWhatTheyRecorded(t *testing.T) {
	pool := dbtest.NewPool(t)
	seedLedger(t, pool)
	const otherID = "'00000000-0000-0000-0000-000000000009'"
	cases := []struct {
		table, rule string
		changes     []string
	}{
		{"interventions", "what was proposed is fixed", []string{
			"id = " + otherID, "seq = seq + 1", "kind = 'other'", "subject_kind = 'other'", "subject_id = 'other'",
			"reason = 'other'", "evidence = '{other}'", `expect = '{"state": "off"}'`, "proposed_by = 'other'",
			"client_key = 'other'", "created_at = created_at + interval '1 hour'",
			`args = '{"n": 2}'`, `args = '{"n": 2}', status = 'refused'`,
			`args = NULL, status = 'executed'`,
		}},
		{"tasks", "what was claimed is fixed", []string{
			"id = " + otherID, "seq = seq + 1", "agent = 'other'", "kind = 'other'", "subject_kind = 'other'",
			"subject_id = 'other'", `payload = '{"n": 2}'`, "priority = 2", "claimed_at = claimed_at + interval '1 hour'",
		}},
		{"reports", "what was reported is fixed", []string{
			"id = " + otherID, "seq = seq + 1", "task_id = " + otherID, "agent = 'other'", "subject_kind = 'other'",
			"subject_id = 'other'", "title = 'other'", "body = 'other'", "evidence = '{other}'",
			"created_at = created_at + interval '1 hour'",
		}},
		{"outcomes", "the goal is fixed", []string{
			"seq = seq + 1", "intervention_id = " + otherID, "kind = 'other'", "subject_kind = 'other'",
			"subject_id = 'other'", "goal = 'other'", "executed_at = executed_at + interval '1 hour'",
			"deadline = deadline + interval '1 hour'",
		}},
	}
	for _, c := range cases {
		for _, change := range c.changes {
			t.Run(c.table+" "+change, func(t *testing.T) {
				wantRefused(t, pool, "UPDATE "+c.table+" SET "+change, c.table, c.rule)
			})
		}
	}
}

// Recorded any earlier, they would be read in place of what was proposed.
func TestOnlyAnExecutedRowHasExecutedArgs(t *testing.T) {
	pool := dbtest.NewPool(t)
	seedLedger(t, pool)
	for _, change := range []string{`executed_args = '{"n": 2}'`, `executed_args = '{"n": 2}', status = 'refused'`} {
		t.Run(change, func(t *testing.T) {
			_, err := pool.Exec(context.Background(), "UPDATE interventions SET "+change)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.ConstraintName != "interventions_executed_args_match_status" {
				t.Errorf("got error %v, want interventions_executed_args_match_status", err)
			}
		})
	}
}

func TestRollbackRemovesTheLedgerGuard(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPool(t)
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	// Postgres keeps a function while a trigger uses it, so no function means no triggers either.
	wantFunctions := func(when string, want int) {
		t.Helper()
		var n int
		err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_proc
WHERE proname = 'refuse_ledger_change' AND pronamespace = current_schema()::regnamespace`).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("refuse_ledger_change functions %s = %d, want %d", when, n, want)
		}
	}
	wantFunctions("after Migrate", 1)
	if err := postgres.Rollback(ctx, db); err != nil {
		t.Fatal(err)
	}
	wantFunctions("after Rollback", 0)
	if err := postgres.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	wantRefused(t, pool, "DELETE FROM interventions", "interventions", "ledger rows are never removed")
}

func TestRollbackKeepsTheArgsThatRan(t *testing.T) {
	for name, tc := range map[string]struct{ change, want string }{
		"other args":   {`executed_args = '{"n": 2}', status = 'executed'`, `{"n": 2}`},
		"no args":      {`executed_args = 'null', status = 'executed'`, "none"},
		"not executed": {`status = 'refused'`, `{"n": 1}`},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			pool := dbtest.NewPool(t)
			seedLedger(t, pool)
			db := stdlib.OpenDBFromPool(pool)
			defer db.Close()
			if _, err := pool.Exec(ctx, "UPDATE interventions SET "+tc.change); err != nil {
				t.Fatal(err)
			}
			// Rollback undoes every migration, the tables too; this undoes the guard alone.
			migrations, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("migrations"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := migrations.DownTo(ctx, 5); err != nil {
				t.Fatal(err)
			}
			var got string
			if err := pool.QueryRow(ctx, "SELECT COALESCE(args::text, 'none') FROM interventions").Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("args after the rollback = %s, want %s", got, tc.want)
			}
		})
	}
}

// seedLedger stores one unfinished row in each ledger table.
func seedLedger(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `
INSERT INTO interventions (id, kind, subject_kind, subject_id, reason, evidence, expect, args, status,
	proposed_by, client_key, created_at, expires_at)
VALUES ('00000000-0000-0000-0000-000000000001', 'reset', 'widget', 'w1', 'stuck', '{}', '{"state": "on"}', '{"n": 1}',
	'pending_approval', 'a1', 'k1', now(), now() + interval '1 hour');
INSERT INTO tasks (id, agent, kind, subject_kind, subject_id, payload, priority, claimed_at)
VALUES ('00000000-0000-0000-0000-000000000002', 'a1', 'stuck', 'widget', 'w1', '{"n": 1}', 1, now());
INSERT INTO reports (id, task_id, agent, subject_kind, subject_id, title, body, evidence, created_at)
VALUES ('00000000-0000-0000-0000-000000000003', '00000000-0000-0000-0000-000000000002', 'a1', 'widget', 'w1',
	'title', 'body', '{}', now());
INSERT INTO outcomes (intervention_id, kind, subject_kind, subject_id, goal, status, executed_at, deadline)
VALUES ('00000000-0000-0000-0000-000000000001', 'reset', 'widget', 'w1', 'running', 'pending', now(),
	now() + interval '1 hour');`)
	if err != nil {
		t.Fatalf("seed the ledger: %v", err)
	}
}

// wantRefused runs sql and fails t unless the error names the table and the rule.
func wantRefused(t *testing.T, pool *pgxpool.Pool, sql, table, rule string) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql)
	want := " refused on " + table + ": " + rule
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || !strings.HasSuffix(pg.Message, want) {
		t.Errorf("%s: got error %v, want one ending %q", sql, err, want)
	}
}
