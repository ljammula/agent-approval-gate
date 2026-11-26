package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ljammula/agent-approval-gate/core/router"
)

// TaskStore is a router.TaskStore over Postgres.
type TaskStore struct {
	pool *pgxpool.Pool
}

var _ router.TaskStore = (*TaskStore)(nil)

// NewTaskStore keeps tasks in the schema on pool's search path; see Migrate.
func NewTaskStore(pool *pgxpool.Pool) *TaskStore { return &TaskStore{pool: pool} }

// ClaimTask runs the budget count, the dedupe check and the insert in one transaction that holds
// an advisory lock for the agent, so a second claim by the agent waits and then sees the first.
func (s *TaskStore) ClaimTask(ctx context.Context, t router.Task, lim router.ClaimLimits) (router.ClaimResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return router.Claimed, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	res, err := claimInTx(ctx, tx, t, lim)
	err = mapTaskError(err)
	if err != nil || res != router.Claimed {
		return res, err
	}
	return res, tx.Commit(ctx)
}

func claimInTx(ctx context.Context, tx pgx.Tx, t router.Task, lim router.ClaimLimits) (router.ClaimResult, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('tasks:' || $1::text))`, t.Agent); err != nil {
		return router.Claimed, err
	}
	var used int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM tasks WHERE agent = $1 AND claimed_at > $2`,
		t.Agent, micro(lim.BudgetSince)).Scan(&used); err != nil {
		return router.Claimed, err
	}
	if used >= lim.Budget {
		return router.OverBudget, nil
	}
	var duplicate bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tasks
WHERE kind = $1 AND subject_kind = $2 AND subject_id = $3 AND claimed_at > $4)`,
		t.Kind, t.Subject.Kind, t.Subject.ID, micro(lim.DedupeSince)).Scan(&duplicate); err != nil {
		return router.Claimed, err
	}
	if duplicate {
		return router.Duplicate, nil
	}
	payload := []byte(t.Payload)
	if payload == nil {
		payload = []byte("null")
	}
	_, err := tx.Exec(ctx, `INSERT INTO tasks (id, agent, kind, subject_kind, subject_id, payload, priority, claimed_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		t.ID, t.Agent, t.Kind, t.Subject.Kind, t.Subject.ID, payload, t.Priority, micro(t.ClaimedAt))
	return router.Claimed, err
}

func (s *TaskStore) Info(ctx context.Context, id uuid.UUID) (router.TaskInfo, error) {
	var info router.TaskInfo
	err := s.pool.QueryRow(ctx, `SELECT agent, subject_kind, subject_id, finished_at IS NOT NULL FROM tasks WHERE id = $1`, id).
		Scan(&info.Agent, &info.Subject.Kind, &info.Subject.ID, &info.Finished)
	if errors.Is(err, pgx.ErrNoRows) {
		return router.TaskInfo{}, router.ErrTaskNotFound
	}
	return info, err
}

func (s *TaskStore) FinishTask(ctx context.Context, id uuid.UUID, outcome router.Outcome, note string, at time.Time) error {
	tag, err := s.pool.Exec(ctx, `UPDATE tasks SET outcome = $2, note = $3, finished_at = $4
WHERE id = $1 AND finished_at IS NULL`, id, string(outcome), note, micro(at))
	if err != nil || tag.RowsAffected() == 1 {
		return err
	}
	if _, err := s.Info(ctx, id); err != nil {
		return fmt.Errorf("finish task: %w", err)
	}
	return router.ErrAlreadyFinished
}
