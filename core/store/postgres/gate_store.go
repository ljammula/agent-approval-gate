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
)

// GateStore is a gate.Store over Postgres.
type GateStore struct {
	pool *pgxpool.Pool
}

var _ gate.Store = (*GateStore)(nil)

// NewGateStore keeps interventions in the schema on pool's search path; see Migrate.
func NewGateStore(pool *pgxpool.Pool) *GateStore { return &GateStore{pool: pool} }

func (s *GateStore) Create(ctx context.Context, iv gate.Intervention) error {
	expect, err := encodeJSON(iv.Expect)
	if err != nil {
		return fmt.Errorf("%w: expect: %v", gate.ErrInvalid, err)
	}
	if expect == nil {
		expect = []byte("null")
	}
	args, err := encodeJSON(iv.Args)
	if err != nil {
		return fmt.Errorf("%w: args: %v", gate.ErrInvalid, err)
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO interventions (`+columns+`)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)`,
		iv.ID, string(iv.Kind), iv.Subject.Kind, iv.Subject.ID, iv.Reason, evidenceOrEmpty(iv.Evidence), expect, args, string(iv.Status),
		iv.ProposedBy, iv.ClientKey, iv.DecidedBy, iv.DecisionNote, iv.Outcome,
		micro(iv.CreatedAt), micro(iv.ExpiresAt), microPtr(iv.DecidedAt), microPtr(iv.ExecutedAt), iv.ClaimToken, iv.RequestHash)
	return mapCreateError(err)
}

// one runs a query that yields at most one row.
func (s *GateStore) one(ctx context.Context, sql string, args ...any) (gate.Intervention, bool, error) {
	iv, err := scan(s.pool.QueryRow(ctx, sql, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return gate.Intervention{}, false, nil
	}
	return iv, err == nil, err
}

func (s *GateStore) ByKey(ctx context.Context, proposedBy, clientKey string) (gate.Intervention, bool, error) {
	return s.one(ctx, `SELECT `+columns+` FROM interventions WHERE proposed_by = $1 AND client_key = $2`, proposedBy, clientKey)
}

func (s *GateStore) PendingFor(ctx context.Context, sub gate.Subject) (gate.Intervention, bool, error) {
	return s.one(ctx, `SELECT `+columns+` FROM interventions
WHERE subject_kind = $1 AND subject_id = $2 AND status = $3`, sub.Kind, sub.ID, string(gate.StatusPending))
}

func (s *GateStore) Get(ctx context.Context, id uuid.UUID) (gate.Intervention, error) {
	iv, found, err := s.one(ctx, `SELECT `+columns+` FROM interventions WHERE id = $1`, id)
	if err != nil {
		return gate.Intervention{}, err
	}
	if !found {
		return gate.Intervention{}, gate.ErrNotFound
	}
	return iv, nil
}

func (s *GateStore) List(ctx context.Context, f gate.Filter) ([]gate.Intervention, error) {
	if f.Limit < 1 || f.Limit > gate.MaxList {
		f.Limit = gate.MaxList
	}
	before, err := s.listPosition(ctx, f.Before)
	if err != nil {
		return nil, err
	}
	where, args := listWhere(f, before)
	args = append(args, f.Limit)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`SELECT %s FROM interventions%s
ORDER BY created_at DESC, seq DESC LIMIT $%d`, columns, where, len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []gate.Intervention{}
	for rows.Next() {
		iv, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, iv)
	}
	return out, rows.Err()
}

type listPosition struct {
	createdAt time.Time
	seq       int64
}

func (s *GateStore) listPosition(ctx context.Context, id *uuid.UUID) (*listPosition, error) {
	if id == nil {
		return nil, nil
	}
	var pos listPosition
	err := s.pool.QueryRow(ctx, `SELECT created_at, seq FROM interventions WHERE id = $1`, *id).Scan(&pos.createdAt, &pos.seq)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, gate.ErrUnknownBefore
	}
	if err != nil {
		return nil, fmt.Errorf("look up intervention cursor: %w", err)
	}
	return &pos, nil
}

// listWhere is the WHERE clause (with its leading space, or empty) and the values for f's
// non-empty fields; every value is a placeholder.
func listWhere(f gate.Filter, before *listPosition) (string, []any) {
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
	if f.ProposedBy != "" {
		add("proposed_by = $%d", f.ProposedBy)
	}
	if !f.Since.IsZero() {
		add("created_at >= $%d", micro(f.Since))
	}
	if !f.Until.IsZero() {
		add("created_at < $%d", micro(f.Until))
	}
	if before != nil {
		args = append(args, before.createdAt, before.seq)
		conds = append(conds, fmt.Sprintf("(created_at, seq) < ($%d, $%d)", len(args)-1, len(args)))
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func (s *GateStore) ExpireDue(ctx context.Context, now time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE interventions SET
	status = CASE WHEN decided_by = '' THEN 'expired' ELSE 'failed' END,
	outcome = CASE WHEN decided_by = '' THEN outcome ELSE $2::text END
WHERE status = 'pending_approval'
  AND ((decided_by = '' AND expires_at <= $1)
    OR (decided_by <> '' AND decided_at + make_interval(secs => $3) <= $1))`,
		micro(now), gate.InterruptedOutcome, gate.ApprovalGrace.Seconds())
	return err
}

func (s *GateStore) Claim(ctx context.Context, id uuid.UUID, by, note string, at time.Time, token uuid.UUID) error {
	if by == "" {
		return fmt.Errorf("%w: claim needs a decider", gate.ErrInvalid)
	}
	at = micro(at)
	tag, err := s.pool.Exec(ctx, `UPDATE interventions SET decided_by = $2, decision_note = $3, decided_at = $4, claim_token = $5
WHERE id = $1 AND status = 'pending_approval' AND decided_by = '' AND expires_at > $4`, id, by, note, at, token)
	if err != nil || tag.RowsAffected() == 1 {
		return err
	}
	return s.whyNotDecidable(ctx, id, at)
}

func (s *GateStore) Reject(ctx context.Context, id uuid.UUID, by, note string, at time.Time) (gate.Intervention, error) {
	if by == "" {
		return gate.Intervention{}, fmt.Errorf("%w: reject needs a decider", gate.ErrInvalid)
	}
	at = micro(at)
	iv, found, err := s.one(ctx, `UPDATE interventions SET status = 'rejected', decided_by = $2, decision_note = $3, decided_at = $4
WHERE id = $1 AND status = 'pending_approval' AND decided_by = '' AND expires_at > $4
RETURNING `+columns, id, by, note, at)
	if err != nil {
		return gate.Intervention{}, err
	}
	if found {
		return iv, nil
	}
	return gate.Intervention{}, s.whyNotDecidable(ctx, id, at)
}

// whyNotDecidable says why a conditional decision on id did not apply: ErrNotFound, ErrExpired
// (a pending, unclaimed row at or past its expiry) or ErrNotPending.
func (s *GateStore) whyNotDecidable(ctx context.Context, id uuid.UUID, at time.Time) error {
	iv, err := s.Get(ctx, id)
	switch {
	case err != nil:
		return err
	case iv.Status == gate.StatusPending && iv.DecidedBy == "" && !at.Before(iv.ExpiresAt):
		return gate.ErrExpired
	}
	return gate.ErrNotPending
}

func (s *GateStore) Complete(ctx context.Context, id uuid.UUID, c gate.Completion) (gate.Intervention, error) {
	args, err := encodeJSON(c.Args)
	if err != nil {
		return gate.Intervention{}, fmt.Errorf("%w: args: %v", gate.ErrInvalid, err)
	}
	iv, found, err := s.one(ctx, `UPDATE interventions SET status = $2::text, outcome = $3,
	executed_at = CASE WHEN $2::text = 'executed' THEN $4::timestamptz ELSE executed_at END,
	args = CASE WHEN $2::text = 'executed' THEN $5::jsonb ELSE args END
WHERE id = $1 AND status = 'pending_approval' AND decided_by <> ''
RETURNING `+columns, id, string(c.Status), c.Outcome, micro(c.At), args)
	if err != nil {
		return gate.Intervention{}, err
	}
	if found {
		return iv, nil
	}
	if _, err := s.Get(ctx, id); err != nil {
		return gate.Intervention{}, err
	}
	return gate.Intervention{}, gate.ErrNotPending
}
