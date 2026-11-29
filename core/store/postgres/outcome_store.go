package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
)

// OutcomeStore is an outcome.Store over Postgres.
type OutcomeStore struct {
	pool *pgxpool.Pool
}

var _ outcome.Store = (*OutcomeStore)(nil)

// NewOutcomeStore keeps outcomes in the schema on pool's search path; see Migrate.
func NewOutcomeStore(pool *pgxpool.Pool) *OutcomeStore { return &OutcomeStore{pool: pool} }

const outcomeColumns = `intervention_id, kind, subject_kind, subject_id, goal, status, reason, executed_at, deadline, settled_at, read_failures`

func scanOutcome(row pgx.Row) (outcome.Outcome, error) {
	var o outcome.Outcome
	var kind, status, reason string
	err := row.Scan(&o.InterventionID, &kind, &o.Subject.Kind, &o.Subject.ID, &o.Goal, &status, &reason,
		&o.ExecutedAt, &o.Deadline, &o.SettledAt, &o.ReadFailures)
	if err != nil {
		return outcome.Outcome{}, err
	}
	o.Kind, o.Status, o.Reason = gate.Kind(kind), outcome.Status(status), outcome.Reason(reason)
	o.ExecutedAt, o.Deadline, o.SettledAt = micro(o.ExecutedAt), microPtr(o.Deadline), microPtr(o.SettledAt)
	return o, nil
}

func (s *OutcomeStore) Open(ctx context.Context, o outcome.Outcome) (outcome.Outcome, error) {
	_, err := s.pool.Exec(ctx, `INSERT INTO outcomes (intervention_id, kind, subject_kind, subject_id, goal, status, reason, executed_at, deadline, settled_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (intervention_id) DO NOTHING`,
		o.InterventionID, string(o.Kind), o.Subject.Kind, o.Subject.ID, o.Goal, string(o.Status), string(o.Reason),
		micro(o.ExecutedAt), microPtr(o.Deadline), microPtr(o.SettledAt))
	if err != nil {
		return outcome.Outcome{}, mapOutcomeError(err)
	}
	return scanOutcome(s.pool.QueryRow(ctx, `SELECT `+outcomeColumns+` FROM outcomes WHERE intervention_id = $1`, o.InterventionID))
}

func (s *OutcomeStore) Known(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	known := map[uuid.UUID]bool{}
	if len(ids) == 0 {
		return known, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT intervention_id FROM outcomes WHERE intervention_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		known[id] = true
	}
	return known, rows.Err()
}

func (s *OutcomeStore) Due(ctx context.Context, now time.Time, limit int) ([]outcome.Outcome, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+outcomeColumns+` FROM outcomes
WHERE status = 'pending' AND deadline <= $1 ORDER BY deadline, seq LIMIT $2`, micro(now), limit)
	return collectOutcomes(rows, err)
}

func (s *OutcomeStore) RecordReadFailure(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `UPDATE outcomes SET read_failures = read_failures + 1
WHERE intervention_id = $1 AND status = 'pending'`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	return outcome.ErrSettled
}

func (s *OutcomeStore) Settle(ctx context.Context, id uuid.UUID, set outcome.Settlement) (outcome.Outcome, error) {
	o, err := scanOutcome(s.pool.QueryRow(ctx, `UPDATE outcomes SET status = $2, reason = $3, settled_at = $4
WHERE intervention_id = $1 AND status = 'pending' RETURNING `+outcomeColumns, id, string(set.Status), string(set.Reason), micro(set.At)))
	if !errors.Is(err, pgx.ErrNoRows) {
		return o, err
	}
	stored, err := s.Get(ctx, id)
	if err != nil {
		return outcome.Outcome{}, err
	}
	return stored, outcome.ErrSettled
}

func (s *OutcomeStore) Get(ctx context.Context, id uuid.UUID) (outcome.Outcome, error) {
	o, err := scanOutcome(s.pool.QueryRow(ctx, `SELECT `+outcomeColumns+` FROM outcomes WHERE intervention_id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return outcome.Outcome{}, outcome.ErrNotFound
	}
	return o, err
}

func (s *OutcomeStore) List(ctx context.Context, f outcome.Filter) ([]outcome.Outcome, error) {
	if f.Limit < 1 || f.Limit > outcome.MaxList {
		f.Limit = outcome.MaxList
	}
	where, args := outcomeWhere(f)
	args = append(args, f.Limit)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`SELECT %s FROM outcomes%s
ORDER BY executed_at DESC, seq DESC LIMIT $%d`, outcomeColumns, where, len(args)), args...)
	return collectOutcomes(rows, err)
}

func collectOutcomes(rows pgx.Rows, err error) ([]outcome.Outcome, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []outcome.Outcome{}
	for rows.Next() {
		o, err := scanOutcome(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// outcomeWhere is the WHERE clause (with its leading space, or empty) and the values for f's
// non-empty fields; every value is a placeholder.
func outcomeWhere(f outcome.Filter) (string, []any) {
	var conds []string
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	if f.Status != "" {
		add("status = $%d", string(f.Status))
	}
	if f.Kind != "" {
		add("kind = $%d", string(f.Kind))
	}
	if f.Subject != nil {
		add("subject_kind = $%d", f.Subject.Kind)
		add("subject_id = $%d", f.Subject.ID)
	}
	if !f.Since.IsZero() {
		add("executed_at >= $%d", micro(f.Since))
	}
	if !f.Until.IsZero() {
		add("executed_at < $%d", micro(f.Until))
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}
