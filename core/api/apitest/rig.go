// Package apitest gives the API tests one gate, router and report rules over memory stores, one
// action kind and a set of dev tokens, so that the HTTP and MCP tests share them.
package apitest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
	"github.com/ljammula/agent-approval-gate/core/outcome"
	"github.com/ljammula/agent-approval-gate/core/outcome/memstore"
	"github.com/ljammula/agent-approval-gate/core/outcome/outcometest"
	"github.com/ljammula/agent-approval-gate/core/report"
	"github.com/ljammula/agent-approval-gate/core/report/reporttest"
	"github.com/ljammula/agent-approval-gate/core/router"
	"github.com/ljammula/agent-approval-gate/core/router/routertest"
)

// The bearer tokens of the rig's principals.
const (
	AgentToken    = "agent-a1-token-0123456789abcdef0123"
	Agent2Token   = "agent-a2-token-0123456789abcdef0123"
	PersonToken   = "person-p1-token-0123456789abcdef01"
	Person2Token  = "person-p2-token-0123456789abcdef01"
	OutsideToken  = "outside-o1-token-0123456789abcdef0"
	Outside2Token = "outside-o2-token-0123456789abcdef0"
)

// Principals of the rig.
var (
	Agent    = gate.Principal{ID: "a1", Role: gate.RoleAgent}
	Agent2   = gate.Principal{ID: "a2", Role: gate.RoleAgent}
	Person   = gate.Principal{ID: "p1", Role: gate.RolePerson}
	Outside  = gate.Principal{ID: "o1", Role: auth.RoleOutside}
	Outside2 = gate.Principal{ID: "o2", Role: auth.RoleOutside}
)

// Start is the time of the rig's clock.
var Start = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

// Kind is the rig's action kind "reset": it expects a subject in state "on" and switches it off.
type Kind struct {
	mu       sync.Mutex
	state    string
	Executed int
}

// Name is "reset".
func (*Kind) Name() gate.Kind { return "reset" }

// Check accepts every proposal.
func (*Kind) Check(gate.Proposal) string { return "" }

// Anchor keeps the proposal as it is.
func (*Kind) Anchor(_ context.Context, p gate.Proposal) (gate.Proposal, error) { return p, nil }

// Current reads the state.
func (k *Kind) Current(context.Context, gate.Proposal) (gate.Observed, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return gate.Observed{"state": k.state}, nil
}

// Execute switches the state off.
func (k *Kind) Execute(context.Context, gate.Intervention, gate.Observed, string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.state = "off"
	k.Executed++
	return nil
}

// State is the subject's state now.
func (k *Kind) State() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.state
}

// Rig is the rules over memory stores.
type Rig struct {
	Gate     *gate.Gate
	Store    *gatetest.MemStore // the gate's store
	Outcomes *memstore.Store    // the outcomes of its executed interventions
	Router   *router.Router
	Reports  *report.Reports
	Clock    *gatetest.FixedClock
	Kind     *Kind
	Tokens   *auth.DevTokens
}

// NewRig builds the rig. Agent a1 may propose "reset" and owns kind "stuck" with one open alert
// about widget w1, whose state is "on"; agent a2 owns nothing.
func NewRig(t *testing.T) *Rig {
	t.Helper()
	clk := gatetest.NewFixedClock(Start)
	kind := &Kind{state: "on"}
	store := gatetest.NewMemStore()
	g, err := gate.New(store, clk, gate.Config{
		Actions:    []gate.ActionKind{kind},
		Principals: map[string]gate.Allow{"a1": {Actions: []gate.Kind{"reset"}}, "a2": {Actions: []gate.Kind{"reset"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	tasks := routertest.NewMemTaskStore()
	alerts := routertest.NewFakeAlerts(router.AlertRef{
		Kind: "stuck", Subject: gate.Subject{Kind: "widget", ID: "w1"}, Payload: []byte(`{"state":"on"}`), Priority: 5, OpenedAt: Start,
	})
	rt, err := router.New(tasks, alerts, clk, router.Registry{Owners: map[string][]string{"a1": {"stuck"}, "a2": nil}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return &Rig{
		Gate: g, Store: store, Outcomes: memstore.New(store), Router: rt, Reports: report.New(tasks, reporttest.NewMemStore(tasks), clk), Clock: clk, Kind: kind,
		Tokens: devTokens(t),
	}
}

func devTokens(t *testing.T) *auth.DevTokens {
	t.Helper()
	entry := func(token, id, role string) string {
		return fmt.Sprintf(`{"token":%q,"id":%q,"role":%q}`, token, id, role)
	}
	file := `{"tokens":[` + strings.Join([]string{
		entry(AgentToken, "a1", "agent"), entry(Agent2Token, "a2", "agent"),
		entry(PersonToken, "p1", "person"), entry(Person2Token, "p2", "person"),
		entry(OutsideToken, "o1", "outside"), entry(Outside2Token, "o2", "outside"),
	}, ",") + `]}`
	d, err := auth.ParseDevTokens(strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Propose has agent a1 propose a reset of widget w1 that expects state "on".
func (r *Rig) Propose(t *testing.T, key string) gate.Intervention {
	t.Helper()
	iv, err := r.Gate.Propose(context.Background(), Agent, gate.Proposal{
		Kind: "reset", Subject: gate.Subject{Kind: "widget", ID: "w1"}, Reason: "stuck",
		Evidence: []string{"seen on"}, Expect: map[string]string{"state": "on"}, ClientKey: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	return iv
}

// OpenOutcome stores an executed "reset" of widget id that ran at the given time and opens its
// outcome with the given status: pending is due an hour later, no_goal has no deadline, and the
// others are settled at that deadline.
func (r *Rig) OpenOutcome(t *testing.T, id string, ran time.Time, status outcome.Status) outcome.Outcome {
	t.Helper()
	iv := outcometest.Executed(t, r.Store, id, ran)
	o := outcome.Outcome{InterventionID: iv.ID, Kind: iv.Kind, Subject: iv.Subject, Status: status, ExecutedAt: ran}
	if status != outcome.StatusNoGoal {
		o.Goal = "off"
		due := ran.Add(time.Hour)
		o.Deadline = &due
	}
	if status != outcome.StatusPending {
		settled := ran.Add(time.Hour)
		o.SettledAt = &settled
	}
	stored, err := r.Outcomes.Open(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}
