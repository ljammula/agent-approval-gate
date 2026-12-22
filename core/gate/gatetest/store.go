package gatetest

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// MemStore is an in-memory gate.Store, safe for concurrent use. It returns deep copies of the
// maps and slices it holds.
type MemStore struct {
	mu   sync.Mutex
	rows []gate.Intervention // oldest first
}

// NewMemStore returns an empty store.
func NewMemStore() *MemStore { return &MemStore{} }

// find is the index of the row with id, or -1. The caller holds the lock.
func (s *MemStore) find(id uuid.UUID) int {
	return slices.IndexFunc(s.rows, func(r gate.Intervention) bool { return r.ID == id })
}

func (s *MemStore) Create(_ context.Context, iv gate.Intervention) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.find(iv.ID) >= 0 {
		return fmt.Errorf("%w: id %s is already stored", gate.ErrInvalid, iv.ID)
	}
	for _, r := range s.rows {
		if r.ProposedBy == iv.ProposedBy && r.ClientKey == iv.ClientKey {
			return gate.ErrDuplicateKey
		}
	}
	if iv.Status == gate.StatusPending && s.pendingIndex(iv.Subject) >= 0 {
		return gate.ErrPendingExists
	}
	stored, err := normalize(iv)
	if err != nil {
		return err
	}
	s.rows = append(s.rows, stored)
	return nil
}

// normalize copies iv as a database would keep it: times in UTC to the microsecond, Args and
// Expect through JSON (so numbers come back as float64), and Evidence never nil.
func normalize(iv gate.Intervention) (gate.Intervention, error) {
	iv = clone(iv)
	iv.CreatedAt, iv.ExpiresAt = micro(iv.CreatedAt), micro(iv.ExpiresAt)
	iv.DecidedAt, iv.ExecutedAt = microPtr(iv.DecidedAt), microPtr(iv.ExecutedAt)
	if iv.Evidence == nil {
		iv.Evidence = []string{}
	}
	var err error
	if iv.Args, err = jsonRoundTrip(iv.Args); err != nil {
		return iv, fmt.Errorf("%w: args: %v", gate.ErrInvalid, err)
	}
	if iv.Expect, err = jsonRoundTrip(iv.Expect); err != nil {
		return iv, fmt.Errorf("%w: expect: %v", gate.ErrInvalid, err)
	}
	return iv, nil
}

func jsonRoundTrip[M ~map[string]V, V any](m M) (M, error) {
	if m == nil {
		return nil, nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	var out M
	err = json.Unmarshal(raw, &out)
	return out, err
}

func micro(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func microPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	m := micro(*t)
	return &m
}

// pendingIndex is the index of the pending row about s, or -1. The caller holds the lock.
func (s *MemStore) pendingIndex(sub gate.Subject) int {
	return slices.IndexFunc(s.rows, func(r gate.Intervention) bool {
		return r.Status == gate.StatusPending && r.Subject == sub
	})
}

func (s *MemStore) ByKey(_ context.Context, proposedBy, clientKey string) (gate.Intervention, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.rows, func(r gate.Intervention) bool {
		return r.ProposedBy == proposedBy && r.ClientKey == clientKey
	})
	if i < 0 {
		return gate.Intervention{}, false, nil
	}
	return clone(s.rows[i]), true, nil
}

func (s *MemStore) PendingFor(_ context.Context, sub gate.Subject) (gate.Intervention, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.pendingIndex(sub)
	if i < 0 {
		return gate.Intervention{}, false, nil
	}
	return clone(s.rows[i]), true, nil
}

func (s *MemStore) Get(_ context.Context, id uuid.UUID) (gate.Intervention, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return gate.Intervention{}, gate.ErrNotFound
	}
	return clone(s.rows[i]), nil
}

func (s *MemStore) List(_ context.Context, f gate.Filter) ([]gate.Intervention, error) {
	if f.Limit < 1 || f.Limit > gate.MaxList {
		f.Limit = gate.MaxList
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	anchor := -1
	if f.Before != nil {
		anchor = s.find(*f.Before)
		if anchor < 0 {
			return nil, gate.ErrUnknownBefore
		}
	}
	out := []gate.Intervention{}
	for i := len(s.rows) - 1; i >= 0; i-- {
		if anchor >= 0 {
			cmp := s.rows[i].CreatedAt.Compare(s.rows[anchor].CreatedAt)
			if cmp > 0 || (cmp == 0 && i >= anchor) {
				continue
			}
		}
		if matches(s.rows[i], f) {
			out = append(out, clone(s.rows[i]))
		}
	}
	// Newest first by creation time; rows created at the same time keep newest-stored first.
	slices.SortStableFunc(out, func(a, b gate.Intervention) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out[:min(len(out), f.Limit)], nil
}

func matches(r gate.Intervention, f gate.Filter) bool {
	switch {
	case f.Status != "" && r.Status != f.Status,
		f.Kind != "" && r.Kind != f.Kind,
		f.Subject != nil && r.Subject != *f.Subject,
		f.ProposedBy != "" && r.ProposedBy != f.ProposedBy,
		!f.Since.IsZero() && r.CreatedAt.Before(micro(f.Since)),
		!f.Until.IsZero() && !r.CreatedAt.Before(micro(f.Until)):
		return false
	}
	return true
}

func (s *MemStore) ExpireDue(_ context.Context, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.rows {
		r := &s.rows[i]
		if r.Status != gate.StatusPending {
			continue
		}
		switch {
		case r.DecidedBy == "" && !micro(now).Before(r.ExpiresAt):
			r.Status = gate.StatusExpired
		case r.DecidedBy != "" && r.DecidedAt != nil && !micro(now).Before(r.DecidedAt.Add(gate.ApprovalGrace)):
			r.Status, r.Outcome = gate.StatusFailed, gate.InterruptedOutcome
		}
	}
	return nil
}

func (s *MemStore) Claim(_ context.Context, id uuid.UUID, by, note string, at time.Time, token uuid.UUID) error {
	if by == "" {
		return fmt.Errorf("%w: claim needs a decider", gate.ErrInvalid)
	}
	at = micro(at)
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return gate.ErrNotFound
	}
	r := &s.rows[i]
	switch {
	case r.Status != gate.StatusPending || r.DecidedBy != "":
		return gate.ErrNotPending
	case !at.Before(r.ExpiresAt):
		return gate.ErrExpired
	}
	r.DecidedBy, r.DecisionNote, r.DecidedAt, r.ClaimToken = by, note, &at, token
	return nil
}

func (s *MemStore) Reject(_ context.Context, id uuid.UUID, by, note string, at time.Time) (gate.Intervention, error) {
	if by == "" {
		return gate.Intervention{}, fmt.Errorf("%w: reject needs a decider", gate.ErrInvalid)
	}
	at = micro(at)
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return gate.Intervention{}, gate.ErrNotFound
	}
	r := &s.rows[i]
	switch {
	case r.Status != gate.StatusPending || r.DecidedBy != "":
		return gate.Intervention{}, gate.ErrNotPending
	case !at.Before(r.ExpiresAt):
		return gate.Intervention{}, gate.ErrExpired
	}
	r.Status, r.DecidedBy, r.DecisionNote, r.DecidedAt = gate.StatusRejected, by, note, &at
	return clone(*r), nil
}

func (s *MemStore) Complete(_ context.Context, id uuid.UUID, c gate.Completion) (gate.Intervention, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return gate.Intervention{}, gate.ErrNotFound
	}
	r := &s.rows[i]
	if r.Status != gate.StatusPending || r.DecidedBy == "" {
		return gate.Intervention{}, gate.ErrNotPending
	}
	r.Status, r.Outcome = c.Status, c.Outcome
	if c.Status == gate.StatusExecuted {
		args, err := jsonRoundTrip(c.Args)
		if err != nil {
			return gate.Intervention{}, fmt.Errorf("%w: args: %v", gate.ErrInvalid, err)
		}
		r.ExecutedAt, r.Args = microPtr(&c.At), args
	}
	return clone(*r), nil
}

// clone deep-copies the maps, slices and times of iv.
func clone(iv gate.Intervention) gate.Intervention {
	iv.Evidence = slices.Clone(iv.Evidence)
	iv.Expect = maps.Clone(iv.Expect)
	iv.Args = cloneArgs(iv.Args)
	iv.DecidedAt = cloneTime(iv.DecidedAt)
	iv.ExecutedAt = cloneTime(iv.ExecutedAt)
	return iv
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	c := *t
	return &c
}

func cloneArgs(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneArgs(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = cloneValue(e)
		}
		return out
	case []string:
		return slices.Clone(x)
	case map[string]string:
		return maps.Clone(x)
	}
	return v
}
