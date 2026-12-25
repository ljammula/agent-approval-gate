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

	"github.com/ljammula/agent-approval-gate/core/report"
)

// ReportStore is a report.Store over Postgres.
type ReportStore struct {
	pool *pgxpool.Pool
}

var _ report.Store = (*ReportStore)(nil)

// NewReportStore keeps reports in the schema on pool's search path; see Migrate.
func NewReportStore(pool *pgxpool.Pool) *ReportStore { return &ReportStore{pool: pool} }

const reportColumns = `id, task_id, agent, subject_kind, subject_id, title, body, evidence, created_at,
	acked_by, ack_note, acked_at`

func scanReport(row pgx.Row) (report.Report, error) {
	var r report.Report
	err := row.Scan(&r.ID, &r.TaskID, &r.Agent, &r.Subject.Kind, &r.Subject.ID, &r.Title, &r.Body, &r.Evidence,
		&r.CreatedAt, &r.AckedBy, &r.AckNote, &r.AckedAt)
	if err != nil {
		return report.Report{}, err
	}
	r.CreatedAt, r.AckedAt = micro(r.CreatedAt), microPtr(r.AckedAt)
	return r, nil
}

func (s *ReportStore) SaveReport(ctx context.Context, r report.Report) (report.Report, error) {
	_, err := s.pool.Exec(ctx, `INSERT INTO reports (id, task_id, agent, subject_kind, subject_id, title, body, evidence, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (task_id) DO NOTHING`,
		r.ID, r.TaskID, r.Agent, r.Subject.Kind, r.Subject.ID, r.Title, r.Body, evidenceOrEmpty(r.Evidence), micro(r.CreatedAt))
	if err != nil {
		return report.Report{}, mapReportError(err)
	}
	return scanReport(s.pool.QueryRow(ctx, `SELECT `+reportColumns+` FROM reports WHERE task_id = $1`, r.TaskID))
}

func (s *ReportStore) GetReport(ctx context.Context, id uuid.UUID) (report.Report, error) {
	r, err := scanReport(s.pool.QueryRow(ctx, `SELECT `+reportColumns+` FROM reports WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return report.Report{}, report.ErrReportNotFound
	}
	return r, err
}

func (s *ReportStore) ListReports(ctx context.Context, f report.Filter) ([]report.Report, error) {
	if f.Limit < 1 || f.Limit > report.MaxList {
		f.Limit = report.MaxList
	}
	before, err := positionOf(ctx, s.pool, "reports", f.Before)
	if err != nil {
		return nil, err
	}
	where, args := reportWhere(f, before)
	args = append(args, f.Limit)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`SELECT %s FROM reports%s
ORDER BY created_at DESC, seq DESC LIMIT $%d`, reportColumns, where, len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []report.Report{}
	for rows.Next() {
		r, err := scanReport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// reportWhere is the WHERE clause (with its leading space, or empty) and the values for f's
// non-empty fields; every value is a placeholder.
func reportWhere(f report.Filter, before *listPosition) (string, []any) {
	var conds []string
	var args []any
	if f.Agent != "" {
		args = append(args, f.Agent)
		conds = append(conds, fmt.Sprintf("agent = $%d", len(args)))
	}
	if f.Acked != nil {
		cond := "acked_at IS NULL"
		if *f.Acked {
			cond = "acked_at IS NOT NULL"
		}
		conds = append(conds, cond)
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

func (s *ReportStore) AckReport(ctx context.Context, id uuid.UUID, by, note string, at time.Time) (report.Report, error) {
	r, err := scanReport(s.pool.QueryRow(ctx, `UPDATE reports SET acked_by = $2, ack_note = $3, acked_at = $4
WHERE id = $1 AND acked_at IS NULL RETURNING `+reportColumns, id, by, note, micro(at)))
	if !errors.Is(err, pgx.ErrNoRows) {
		return r, err
	}
	if _, err := s.GetReport(ctx, id); err != nil {
		return report.Report{}, err
	}
	return report.Report{}, report.ErrAlreadyAcked
}
