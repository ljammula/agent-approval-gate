package gate_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
)

var start = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

// fakeKind is an ActionKind whose answers each test sets.
type fakeKind struct {
	name       gate.Kind
	checkWhy   string
	anchorErr  error
	anchorArgs map[string]any
	current    gate.Observed
	currentErr error
	executeErr error
	onExecute  func(ctx context.Context)

	mu       sync.Mutex
	executed []gate.Intervention
	decider  []string
	seen     []gate.Observed
}

func (k *fakeKind) Name() gate.Kind { return k.name }

func (k *fakeKind) Check(gate.Proposal) string { return k.checkWhy }

func (k *fakeKind) Anchor(_ context.Context, p gate.Proposal) (gate.Proposal, error) {
	if k.anchorArgs != nil {
		p.Args = k.anchorArgs
	}
	return p, k.anchorErr
}

func (k *fakeKind) Current(context.Context, gate.Proposal) (gate.Observed, error) {
	return k.current, k.currentErr
}

func (k *fakeKind) Execute(ctx context.Context, iv gate.Intervention, seen gate.Observed, decider string) error {
	if k.onExecute != nil {
		k.onExecute(ctx)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.executed = append(k.executed, iv)
	k.decider = append(k.decider, decider)
	k.seen = append(k.seen, seen)
	return k.executeErr
}

func (k *fakeKind) executions() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.executed)
}

// env is a gate over a memory store with one agent, one person and two kinds.
type env struct {
	t     *testing.T
	gate  *gate.Gate
	store *gatetest.MemStore
	clock *gatetest.FixedClock
	reset *fakeKind
	pause *fakeKind
}

var (
	agent  = gate.Principal{ID: "agent-1", Role: gate.RoleAgent}
	person = gate.Principal{ID: "alice", Role: gate.RolePerson}
)

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{
		t: t, store: gatetest.NewMemStore(), clock: gatetest.NewFixedClock(start),
		reset: &fakeKind{name: "reset", current: gate.Observed{"state": "on"}},
		pause: &fakeKind{name: "pause", current: gate.Observed{"state": "on"}},
	}
	cfg := gate.Config{
		Actions:    []gate.ActionKind{e.reset, e.pause},
		Principals: map[string]gate.Allow{"agent-1": {Actions: []gate.Kind{"reset"}}, "agent-2": {Actions: []gate.Kind{"reset", "pause"}}},
	}
	g, err := gate.New(e.store, e.clock, cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.gate = g
	return e
}

// proposal is a valid proposal of kind reset about widget w1.
func proposal(key string) gate.Proposal {
	return gate.Proposal{
		Kind: "reset", Subject: gate.Subject{Kind: "widget", ID: "w1"}, Reason: "stuck",
		Evidence: []string{"no heartbeat"}, Expect: map[string]string{"state": "on"},
		Args: map[string]any{"mode": "soft"}, ClientKey: key,
	}
}

// propose proposes p as agent-1 and fails the test on an error.
func (e *env) propose(p gate.Proposal) gate.Intervention {
	e.t.Helper()
	iv, err := e.gate.Propose(context.Background(), agent, p)
	if err != nil {
		e.t.Fatalf("Propose: %v", err)
	}
	return iv
}

// pending proposes a valid proposal and checks that it is pending.
func (e *env) pending(key string) gate.Intervention {
	e.t.Helper()
	iv := e.propose(proposal(key))
	if iv.Status != gate.StatusPending {
		e.t.Fatalf("status = %q (%s), want pending_approval", iv.Status, iv.Outcome)
	}
	return iv
}

func (e *env) rows() []gate.Intervention {
	e.t.Helper()
	rows, err := e.store.List(context.Background(), gate.Filter{})
	if err != nil {
		e.t.Fatal(err)
	}
	return rows
}

// raceStore runs before once ahead of the next Create, to stage a race.
type raceStore struct {
	*gatetest.MemStore
	before func()
}

func (s *raceStore) Create(ctx context.Context, iv gate.Intervention) error {
	if s.before != nil {
		f := s.before
		s.before = nil
		f()
	}
	return s.MemStore.Create(ctx, iv)
}

func newID() uuid.UUID { return uuid.New() }

// flakyStore fails its first completeFails calls to Complete with a plain error.
type flakyStore struct {
	*gatetest.MemStore
	completeFails int
	completeCalls int
}

func (s *flakyStore) Complete(ctx context.Context, id uuid.UUID, c gate.Completion) (gate.Intervention, error) {
	s.completeCalls++
	if s.completeCalls <= s.completeFails {
		return gate.Intervention{}, errors.New("connection reset")
	}
	return s.MemStore.Complete(ctx, id, c)
}

// lostReplyStore applies its first Complete and then reports a plain error, as a dropped
// connection after the commit would.
type lostReplyStore struct {
	*gatetest.MemStore
	calls int
}

func (s *lostReplyStore) Complete(ctx context.Context, id uuid.UUID, c gate.Completion) (gate.Intervention, error) {
	s.calls++
	iv, err := s.MemStore.Complete(ctx, id, c)
	if s.calls == 1 && err == nil {
		return gate.Intervention{}, errors.New("connection reset after commit")
	}
	return iv, err
}

// lateKeyStore hides the client key from the first ByKey and then loses the race on Create, as a
// concurrent proposal that commits in between would.
type lateKeyStore struct {
	*gatetest.MemStore
	byKeyCalls int
}

func (s *lateKeyStore) ByKey(ctx context.Context, by, key string) (gate.Intervention, bool, error) {
	s.byKeyCalls++
	if s.byKeyCalls == 1 {
		return gate.Intervention{}, false, nil
	}
	return s.MemStore.ByKey(ctx, by, key)
}

func (s *lateKeyStore) Create(context.Context, gate.Intervention) error { return gate.ErrDuplicateKey }

// invalidStore fails every Complete with ErrInvalid.
type invalidStore struct {
	*gatetest.MemStore
	calls int
}

func (s *invalidStore) Complete(context.Context, uuid.UUID, gate.Completion) (gate.Intervention, error) {
	s.calls++
	return gate.Intervention{}, gate.ErrInvalid
}

func (s *lateKeyStore) PendingFor(context.Context, gate.Subject) (gate.Intervention, bool, error) {
	return gate.Intervention{}, false, nil
}

// lostClaimStore decides each Claim call through lose: whether the claim commits and the error the
// caller sees instead of the reply (nil for a normal reply). getErr, when set, fails every Get
// made after the first Claim, as an unreachable store would.
type lostClaimStore struct {
	*gatetest.MemStore
	lose   func(call int) (commit bool, replyErr error)
	getErr error
	// afterCommit, when set, runs after a claim commits and before its reply (or error) returns.
	afterCommit func(call int)

	mu    sync.Mutex
	calls int
}

func (s *lostClaimStore) Claim(ctx context.Context, id uuid.UUID, by, note string, at time.Time, token uuid.UUID) error {
	s.mu.Lock()
	s.calls++
	call := s.calls
	s.mu.Unlock()
	commit, replyErr := s.lose(call)
	if !commit {
		return replyErr
	}
	if err := s.MemStore.Claim(context.WithoutCancel(ctx), id, by, note, at, token); err != nil {
		return err
	}
	if s.afterCommit != nil {
		s.afterCommit(call)
	}
	return replyErr
}

func (s *lostClaimStore) Get(ctx context.Context, id uuid.UUID) (gate.Intervention, error) {
	s.mu.Lock()
	failing := s.getErr != nil && s.calls > 0
	s.mu.Unlock()
	if failing {
		return gate.Intervention{}, s.getErr
	}
	return s.MemStore.Get(ctx, id)
}

func (s *lostClaimStore) claimCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// lateCompleteStore moves the clock by advance after a claim, then lets ExpireDue fail the row
// before the gate's own Complete, as another gate would.
type lateCompleteStore struct {
	*gatetest.MemStore
	clock   *gatetest.FixedClock
	advance time.Duration
}

func (s *lateCompleteStore) Claim(ctx context.Context, id uuid.UUID, by, note string, at time.Time, token uuid.UUID) error {
	if err := s.MemStore.Claim(ctx, id, by, note, at, token); err != nil {
		return err
	}
	s.clock.Advance(s.advance)
	return s.MemStore.ExpireDue(ctx, s.clock.Now())
}
