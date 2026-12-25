// Package reporttest holds the in-memory report store and the store contract the report tests share.
package reporttest

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/report"
)

// MemStore is an in-memory report.Store, safe for concurrent use. Like a database with a foreign
// key, it refuses a report for a task its task log does not know. It returns copies.
type MemStore struct {
	tasks report.Tasks
	mu    sync.Mutex
	rows  []report.Report // oldest first
}

// NewMemStore returns an empty store that checks reports against tasks.
func NewMemStore(tasks report.Tasks) *MemStore { return &MemStore{tasks: tasks} }

var _ report.Store = (*MemStore)(nil)

func micro(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func clone(r report.Report) report.Report {
	r.Evidence = slices.Clone(r.Evidence)
	if r.Evidence == nil {
		r.Evidence = []string{}
	}
	r.CreatedAt = micro(r.CreatedAt)
	if r.AckedAt != nil {
		at := micro(*r.AckedAt)
		r.AckedAt = &at
	}
	return r
}

func (s *MemStore) SaveReport(ctx context.Context, r report.Report) (report.Report, error) {
	if _, err := s.tasks.Info(ctx, r.TaskID); err != nil {
		return report.Report{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, have := range s.rows {
		if have.TaskID == r.TaskID {
			return clone(have), nil
		}
	}
	if slices.ContainsFunc(s.rows, func(have report.Report) bool { return have.ID == r.ID }) {
		return report.Report{}, fmt.Errorf("%w: report id is already stored", gate.ErrInvalid)
	}
	s.rows = append(s.rows, clone(r))
	return clone(r), nil
}

func (s *MemStore) GetReport(_ context.Context, id uuid.UUID) (report.Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return report.Report{}, report.ErrReportNotFound
	}
	return clone(s.rows[i]), nil
}

func (s *MemStore) find(id uuid.UUID) int {
	return slices.IndexFunc(s.rows, func(r report.Report) bool { return r.ID == id })
}

func (s *MemStore) ListReports(_ context.Context, f report.Filter) ([]report.Report, error) {
	if f.Limit < 1 || f.Limit > report.MaxList {
		f.Limit = report.MaxList
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	newest := slices.Clone(s.rows)
	slices.Reverse(newest)
	slices.SortStableFunc(newest, func(a, b report.Report) int { return b.CreatedAt.Compare(a.CreatedAt) })
	if f.Before != nil {
		i := slices.IndexFunc(newest, func(r report.Report) bool { return r.ID == *f.Before })
		if i < 0 {
			return nil, gate.ErrUnknownBefore
		}
		newest = newest[i+1:]
	}
	out := []report.Report{}
	for _, r := range newest {
		if len(out) == f.Limit {
			break
		}
		if (f.Agent == "" || r.Agent == f.Agent) && (f.Acked == nil || (r.AckedAt != nil) == *f.Acked) {
			out = append(out, clone(r))
		}
	}
	return out, nil
}

func (s *MemStore) AckReport(_ context.Context, id uuid.UUID, by, note string, at time.Time) (report.Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	switch {
	case i < 0:
		return report.Report{}, report.ErrReportNotFound
	case s.rows[i].AckedAt != nil:
		return report.Report{}, report.ErrAlreadyAcked
	}
	at = micro(at)
	s.rows[i].AckedBy, s.rows[i].AckNote, s.rows[i].AckedAt = by, note, &at
	return clone(s.rows[i]), nil
}
