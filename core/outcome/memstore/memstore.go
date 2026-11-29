// Package memstore is an in-memory outcome.Store, for tests and for a process that keeps nothing.
package memstore

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
)

// Store is an in-memory outcome.Store, safe for concurrent use. Like a database with a foreign
// key and check constraints, it refuses an outcome for an intervention its gate does not know and
// a row whose status disagrees with its deadline and settled time. It returns copies.
type Store struct {
	gate outcome.Gate
	mu   sync.Mutex
	rows []outcome.Outcome // oldest stored first
}

// New returns an empty store that checks outcomes against gate.
func New(gate outcome.Gate) *Store { return &Store{gate: gate} }

var _ outcome.Store = (*Store)(nil)

func micro(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func microPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	m := micro(*t)
	return &m
}

func clone(o outcome.Outcome) outcome.Outcome {
	o.ExecutedAt = micro(o.ExecutedAt)
	o.Deadline, o.SettledAt = microPtr(o.Deadline), microPtr(o.SettledAt)
	return o
}

// consistent says whether o's status agrees with its deadline and settled time.
func consistent(o outcome.Outcome) bool {
	if o.Status == outcome.StatusPending {
		return o.Deadline != nil && o.SettledAt == nil
	}
	return o.SettledAt != nil
}

// find is the index of the row of id, or -1. The caller holds the lock.
func (s *Store) find(id uuid.UUID) int {
	return slices.IndexFunc(s.rows, func(o outcome.Outcome) bool { return o.InterventionID == id })
}

func (s *Store) Open(ctx context.Context, o outcome.Outcome) (outcome.Outcome, error) {
	if _, err := s.gate.Get(ctx, o.InterventionID); err != nil {
		return outcome.Outcome{}, err
	}
	if !consistent(o) {
		return outcome.Outcome{}, fmt.Errorf("%w: outcome status disagrees with its deadline and settled time", gate.ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.find(o.InterventionID); i >= 0 {
		return clone(s.rows[i]), nil
	}
	o.ReadFailures = 0
	s.rows = append(s.rows, clone(o))
	return clone(o), nil
}

func (s *Store) Known(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	known := map[uuid.UUID]bool{}
	for _, id := range ids {
		if s.find(id) >= 0 {
			known[id] = true
		}
	}
	return known, nil
}

func (s *Store) Due(_ context.Context, now time.Time, limit int) ([]outcome.Outcome, error) {
	now = micro(now)
	s.mu.Lock()
	defer s.mu.Unlock()
	var due []outcome.Outcome
	for _, o := range s.rows {
		if o.Status == outcome.StatusPending && o.Deadline != nil && !o.Deadline.After(now) {
			due = append(due, clone(o))
		}
	}
	slices.SortStableFunc(due, func(a, b outcome.Outcome) int { return a.Deadline.Compare(*b.Deadline) })
	if limit > 0 && len(due) > limit {
		due = due[:limit]
	}
	return due, nil
}

func (s *Store) RecordReadFailure(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	switch {
	case i < 0:
		return outcome.ErrNotFound
	case s.rows[i].Status != outcome.StatusPending:
		return outcome.ErrSettled
	}
	s.rows[i].ReadFailures++
	return nil
}

func (s *Store) Settle(_ context.Context, id uuid.UUID, set outcome.Settlement) (outcome.Outcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	switch {
	case i < 0:
		return outcome.Outcome{}, outcome.ErrNotFound
	case s.rows[i].Status != outcome.StatusPending:
		return clone(s.rows[i]), outcome.ErrSettled
	}
	at := micro(set.At)
	s.rows[i].Status, s.rows[i].Reason, s.rows[i].SettledAt = set.Status, set.Reason, &at
	return clone(s.rows[i]), nil
}

func (s *Store) Get(_ context.Context, id uuid.UUID) (outcome.Outcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return outcome.Outcome{}, outcome.ErrNotFound
	}
	return clone(s.rows[i]), nil
}

func (s *Store) List(_ context.Context, f outcome.Filter) ([]outcome.Outcome, error) {
	if f.Limit < 1 || f.Limit > outcome.MaxList {
		f.Limit = outcome.MaxList
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	newest := slices.Clone(s.rows)
	slices.Reverse(newest)
	// Newest first by when the action ran; the same time keeps newest-stored first.
	slices.SortStableFunc(newest, func(a, b outcome.Outcome) int { return b.ExecutedAt.Compare(a.ExecutedAt) })
	out := []outcome.Outcome{}
	for _, o := range newest {
		if len(out) == f.Limit {
			break
		}
		if matches(o, f) {
			out = append(out, clone(o))
		}
	}
	return out, nil
}

func matches(o outcome.Outcome, f outcome.Filter) bool {
	switch {
	case f.Status != "" && o.Status != f.Status,
		f.Kind != "" && o.Kind != f.Kind,
		f.Subject != nil && o.Subject != *f.Subject,
		!f.Since.IsZero() && o.ExecutedAt.Before(micro(f.Since)),
		!f.Until.IsZero() && !o.ExecutedAt.Before(micro(f.Until)):
		return false
	}
	return true
}
