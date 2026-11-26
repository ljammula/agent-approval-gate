// Package routertest holds the fakes and the task store contract the router's tests share.
package routertest

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/router"
)

type taskRow struct {
	id        uuid.UUID
	agent     string
	kind      string
	subject   gate.Subject
	claimedAt time.Time
	finished  bool
}

// MemTaskStore is an in-memory router.TaskStore, safe for concurrent use.
type MemTaskStore struct {
	mu   sync.Mutex
	rows []taskRow
	// refused holds the subject IDs whose claim fails with router.ErrUnstorableTask.
	refused map[string]bool
}

// NewMemTaskStore returns an empty store.
func NewMemTaskStore() *MemTaskStore { return &MemTaskStore{} }

var _ router.TaskStore = (*MemTaskStore)(nil)

// Refuse makes ClaimTask fail with router.ErrUnstorableTask for any task whose subject ID is id.
func (s *MemTaskStore) Refuse(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused == nil {
		s.refused = map[string]bool{}
	}
	s.refused[id] = true
}

func micro(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func (s *MemTaskStore) ClaimTask(_ context.Context, t router.Task, lim router.ClaimLimits) (router.ClaimResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(s.rows, func(r taskRow) bool { return r.id == t.ID }) {
		return router.Claimed, fmt.Errorf("%w: task id %s is already stored", gate.ErrInvalid, t.ID)
	}
	if s.refused[t.Subject.ID] {
		return router.Claimed, fmt.Errorf("%w: subject id %q", router.ErrUnstorableTask, t.Subject.ID)
	}
	budgetSince, dedupeSince := micro(lim.BudgetSince), micro(lim.DedupeSince)
	used := 0
	for _, r := range s.rows {
		if r.agent == t.Agent && r.claimedAt.After(budgetSince) {
			used++
		}
	}
	if used >= lim.Budget {
		return router.OverBudget, nil
	}
	if slices.ContainsFunc(s.rows, func(r taskRow) bool {
		return r.kind == t.Kind && r.subject == t.Subject && r.claimedAt.After(dedupeSince)
	}) {
		return router.Duplicate, nil
	}
	s.rows = append(s.rows, taskRow{id: t.ID, agent: t.Agent, kind: t.Kind, subject: t.Subject, claimedAt: micro(t.ClaimedAt)})
	return router.Claimed, nil
}

func (s *MemTaskStore) find(id uuid.UUID) int {
	return slices.IndexFunc(s.rows, func(r taskRow) bool { return r.id == id })
}

func (s *MemTaskStore) Info(_ context.Context, id uuid.UUID) (router.TaskInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return router.TaskInfo{}, router.ErrTaskNotFound
	}
	r := s.rows[i]
	return router.TaskInfo{Agent: r.agent, Subject: r.subject, Finished: r.finished}, nil
}

func (s *MemTaskStore) FinishTask(_ context.Context, id uuid.UUID, _ router.Outcome, _ string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	switch {
	case i < 0:
		return router.ErrTaskNotFound
	case s.rows[i].finished:
		return router.ErrAlreadyFinished
	}
	s.rows[i].finished = true
	return nil
}
