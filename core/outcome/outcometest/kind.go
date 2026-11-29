// Package outcometest holds the test action kind and the store contract the outcome tests share.
package outcometest

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
)

// Epoch is the time the outcome tests start from.
var Epoch = time.Date(2030, 1, 1, 12, 0, 0, 123456789, time.UTC)

// GoalWindow is how long after an action the test kind's goal is due.
const GoalWindow = time.Minute

// KindName is the name of the test kind.
const KindName = gate.Kind("reset")

// Kind is an action kind with a goal for the tests: a widget that should be "off" GoalWindow after
// the action. It reads a map the test controls.
type Kind struct {
	mu      sync.Mutex
	state   map[string]string
	readErr error
	goalErr error
	noGoal  bool
	window  *time.Duration
	zero    bool
	panicIn string // "goal" or "current"
	onRead  func()
}

var (
	_ gate.ActionKind = (*Kind)(nil)
	_ outcome.Watched = (*Kind)(nil)
)

// NewKind returns a kind whose widgets are all unknown to it.
func NewKind() *Kind { return &Kind{state: map[string]string{}} }

// SetState sets a widget's state; "" removes the widget, so reading it finds nothing.
func (k *Kind) SetState(id, state string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if state == "" {
		delete(k.state, id)
		return
	}
	k.state[id] = state
}

// FailReads makes Current return err; nil restores it.
func (k *Kind) FailReads(err error) { k.mu.Lock(); k.readErr = err; k.mu.Unlock() }

// FailGoal makes Goal return err; nil restores it.
func (k *Kind) FailGoal(err error) { k.mu.Lock(); k.goalErr = err; k.mu.Unlock() }

// SetWindow makes the goal due d after the action, instead of GoalWindow.
func (k *Kind) SetWindow(d time.Duration) { k.mu.Lock(); k.window = &d; k.mu.Unlock() }

// ZeroDeadline makes Goal return a zero deadline.
func (k *Kind) ZeroDeadline() { k.mu.Lock(); k.zero = true; k.mu.Unlock() }

// PanicIn makes "goal" (Goal) or "current" (Current) panic; "" restores it.
func (k *Kind) PanicIn(where string) { k.mu.Lock(); k.panicIn = where; k.mu.Unlock() }

// OnRead sets a function Current calls before it answers, with no lock held.
func (k *Kind) OnRead(f func()) { k.mu.Lock(); k.onRead = f; k.mu.Unlock() }

// DeclareNoGoal makes Goal say there is no goal.
func (k *Kind) DeclareNoGoal() { k.mu.Lock(); k.noGoal = true; k.mu.Unlock() }

func (*Kind) Name() gate.Kind                                                  { return KindName }
func (*Kind) Check(gate.Proposal) string                                       { return "" }
func (*Kind) Anchor(_ context.Context, p gate.Proposal) (gate.Proposal, error) { return p, nil }

func (k *Kind) Current(_ context.Context, p gate.Proposal) (gate.Observed, error) {
	k.mu.Lock()
	onRead, panics := k.onRead, k.panicIn == "current"
	k.mu.Unlock()
	if panics {
		panic("test kind: Current panics")
	}
	if onRead != nil {
		onRead()
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.readErr != nil {
		return nil, k.readErr
	}
	state, ok := k.state[p.Subject.ID]
	if !ok {
		return nil, gate.ErrSubjectNotFound
	}
	return gate.Observed{"state": state}, nil
}

func (*Kind) Execute(context.Context, gate.Intervention, gate.Observed, string) error { return nil }

func (k *Kind) Goal(_ context.Context, iv gate.Intervention) (string, time.Time, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.panicIn == "goal" {
		panic("test kind: Goal panics")
	}
	if k.goalErr != nil || k.noGoal {
		return "", time.Time{}, false, k.goalErr
	}
	window := GoalWindow
	if k.window != nil {
		window = *k.window
	}
	if k.zero {
		return "off", time.Time{}, true, nil
	}
	return "off", iv.ExecutedAt.Add(window), true, nil
}

func (*Kind) Reached(_ gate.Intervention, seen gate.Observed) bool { return seen["state"] == "off" }

// Executed stores an executed intervention of the test kind about widget id, run at the given time.
func Executed(t *testing.T, g gate.Store, id string, at time.Time) gate.Intervention {
	t.Helper()
	iv := gate.Intervention{
		ID: uuid.New(), Kind: KindName, Subject: gate.Subject{Kind: "widget", ID: id},
		Reason: "r", Evidence: []string{"e"}, Expect: map[string]string{"state": "on"},
		Status: gate.StatusExecuted, ProposedBy: "a1", ClientKey: uuid.NewString(),
		CreatedAt: at.Add(-time.Minute), ExpiresAt: at.Add(time.Hour), DecidedBy: "p1", DecidedAt: &at, ExecutedAt: &at,
	}
	if err := g.Create(context.Background(), iv); err != nil {
		t.Fatalf("Create: %v", err)
	}
	return iv
}
