package gate_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
)

func (e *env) approve(id uuid.UUID, by gate.Principal, note string) (gate.Intervention, error) {
	return e.gate.Approve(context.Background(), id, by, note)
}

func TestApproveExecutes(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	e.clock.Advance(time.Minute)
	got, err := e.approve(iv.ID, person, " ok ")
	if err != nil {
		t.Fatal(err)
	}
	at := start.Add(time.Minute)
	if got.Status != gate.StatusExecuted || got.Outcome != "ok" || got.DecidedBy != "alice" || got.DecisionNote != "ok" {
		t.Errorf("got %q %q by %q note %q", got.Status, got.Outcome, got.DecidedBy, got.DecisionNote)
	}
	if got.DecidedAt == nil || !got.DecidedAt.Equal(at) || got.ExecutedAt == nil || !got.ExecutedAt.Equal(at) {
		t.Errorf("DecidedAt %v ExecutedAt %v, want both %v", got.DecidedAt, got.ExecutedAt, at)
	}
	if e.reset.executions() != 1 || e.reset.decider[0] != "alice" || e.reset.seen[0]["state"] != "on" {
		t.Errorf("Execute calls = %d, decider %v, seen %v", e.reset.executions(), e.reset.decider, e.reset.seen)
	}
	if e.reset.executed[0].Args["mode"] != "soft" || got.Args["mode"] != "soft" {
		t.Errorf("Execute saw args %v, row %v", e.reset.executed[0].Args, got.Args)
	}
	stored, _ := e.gate.Get(context.Background(), iv.ID)
	if stored.Status != gate.StatusExecuted {
		t.Errorf("stored status = %q", stored.Status)
	}
}

func TestDecidersAreChecked(t *testing.T) {
	cases := []struct {
		name string
		by   gate.Principal
		want error
	}{
		{"agent role", gate.Principal{ID: "bot", Role: gate.RoleAgent}, gate.ErrAgentDecider},
		{"empty role", gate.Principal{ID: "alice"}, gate.ErrAgentDecider},
		{"the proposer", gate.Principal{ID: "agent-1", Role: gate.RolePerson}, gate.ErrSelfApproval},
		{"a person with an allow-list", gate.Principal{ID: "agent-2", Role: gate.RolePerson}, gate.ErrAgentDecider},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			iv := e.pending("k")
			if _, err := e.approve(iv.ID, tc.by, "n"); !errors.Is(err, tc.want) {
				t.Errorf("Approve err = %v, want %v", err, tc.want)
			}
			if _, err := e.gate.Reject(context.Background(), iv.ID, tc.by, "n"); !errors.Is(err, tc.want) {
				t.Errorf("Reject err = %v, want %v", err, tc.want)
			}
			got, _ := e.gate.Get(context.Background(), iv.ID)
			if got.Status != gate.StatusPending || got.DecidedBy != "" || e.reset.executions() != 0 {
				t.Errorf("state changed: %q by %q, %d executions", got.Status, got.DecidedBy, e.reset.executions())
			}
		})
	}
}

func TestApproveUnknownID(t *testing.T) {
	e := newEnv(t)
	if _, err := e.approve(uuid.New(), person, ""); !errors.Is(err, gate.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestApproveNoteBounds(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	if _, err := e.approve(iv.ID, person, strings.Repeat("é", 1001)); !errors.Is(err, gate.ErrInvalid) {
		t.Errorf("long note: err = %v, want ErrInvalid", err)
	}
	if _, err := e.approve(iv.ID, person, "a\x00"); !errors.Is(err, gate.ErrInvalid) {
		t.Errorf("NUL note: err = %v, want ErrInvalid", err)
	}
	if got, err := e.approve(iv.ID, person, strings.Repeat("é", 1000)); err != nil || got.Status != gate.StatusExecuted {
		t.Errorf("1000-rune note: %q, %v", got.Status, err)
	}
}

func TestApproveRechecksExpectInSortedKeyOrder(t *testing.T) {
	cases := []struct {
		name    string
		expect  map[string]string
		current gate.Observed
		outcome string
	}{
		{"value differs", map[string]string{"state": "on"}, gate.Observed{"state": "off"}, `state: expected "on", found "off"`},
		{"key missing", map[string]string{"state": "on"}, gate.Observed{"other": "x"}, `state: expected "on", found nothing`},
		{"first sorted key reported", map[string]string{"b": "1", "a": "1", "c": "1"}, gate.Observed{"a": "1", "b": "2", "c": "3"}, `b: expected "1", found "2"`},
		{"missing before differing", map[string]string{"a": "1", "b": "1"}, gate.Observed{"b": "2"}, `a: expected "1", found nothing`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			p := proposal("k")
			p.Expect = tc.expect
			iv := e.propose(p)
			e.reset.current = tc.current
			got, err := e.approve(iv.ID, person, "")
			if err != nil || got.Status != gate.StatusRefused || got.Outcome != tc.outcome {
				t.Errorf("got %q %q, %v; want refused %q", got.Status, got.Outcome, err, tc.outcome)
			}
			if e.reset.executions() != 0 {
				t.Error("Execute was called")
			}
			if got.ExecutedAt != nil {
				t.Error("a refused row has ExecutedAt")
			}
		})
	}
}

func TestApproveExtraObservedKeysAreIgnored(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	e.reset.current = gate.Observed{"state": "on", "extra": "x"}
	if got, err := e.approve(iv.ID, person, ""); err != nil || got.Status != gate.StatusExecuted {
		t.Errorf("got %q, %v", got.Status, err)
	}
}

func TestApproveWhenKindIsGone(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	g, err := gate.New(e.store, e.clock, gate.Config{Actions: []gate.ActionKind{e.pause}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := g.Approve(context.Background(), iv.ID, person, "")
	if err != nil || got.Status != gate.StatusRefused || got.Outcome != `unknown action kind "reset"` {
		t.Errorf("got %q %q, %v", got.Status, got.Outcome, err)
	}
}

func TestApproveWhenSubjectIsGone(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	e.reset.currentErr = gate.ErrSubjectNotFound
	got, err := e.approve(iv.ID, person, "")
	if err != nil || got.Status != gate.StatusRefused || got.Outcome != "subject not found" {
		t.Errorf("got %q %q, %v", got.Status, got.Outcome, err)
	}
}

func TestApproveWhenCurrentFails(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	e.reset.currentErr = errors.New("backend down")
	got, err := e.approve(iv.ID, person, "")
	if err != nil || got.Status != gate.StatusFailed || got.Outcome != "reading the subject: backend down" {
		t.Errorf("got %q %q, %v", got.Status, got.Outcome, err)
	}
	if e.reset.executions() != 0 {
		t.Error("Execute was called")
	}
}

func TestApproveExecuteRefusedOrFailed(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		status  gate.Status
		outcome string
	}{
		{"refused", gate.Refused("device is locked"), gate.StatusRefused, "device is locked"},
		{"wrapped refusal", errors.Join(errors.New("x"), gate.Refused("nope")), gate.StatusRefused, "x\nnope"},
		{"failed", errors.New("timeout"), gate.StatusFailed, "timeout"},
		// A system's error text is stored: it is scrubbed and cut like every other stored text.
		{"failed with NUL and bad UTF-8", errors.New("bad\x00\xffbyte"), gate.StatusFailed, "bad�byte"},
		{"failed with a long error", errors.New(strings.Repeat("é", 1500)), gate.StatusFailed, strings.Repeat("é", 1000)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			iv := e.pending("k")
			e.reset.executeErr = tc.err
			got, err := e.approve(iv.ID, person, "")
			if err != nil || got.Status != tc.status || got.Outcome != tc.outcome {
				t.Errorf("got %q %q, %v; want %q %q", got.Status, got.Outcome, err, tc.status, tc.outcome)
			}
			if got.ExecutedAt != nil {
				t.Error("a row that did not execute has ExecutedAt")
			}
		})
	}
}

func TestRefusedErrorIsMoveRefused(t *testing.T) {
	err := gate.Refused("why not")
	if !errors.Is(err, gate.ErrMoveRefused) || err.Error() != "why not" {
		t.Errorf("Refused = %q, Is ErrMoveRefused %v", err.Error(), errors.Is(err, gate.ErrMoveRefused))
	}
	if errors.Is(errors.New("why not"), gate.ErrMoveRefused) {
		t.Error("a plain error is ErrMoveRefused")
	}
}

func TestApproveRunsOnce(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	if _, err := e.approve(iv.ID, person, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.approve(iv.ID, person, ""); !errors.Is(err, gate.ErrNotPending) {
		t.Errorf("second approval: err = %v, want ErrNotPending", err)
	}
	if _, err := e.gate.Reject(context.Background(), iv.ID, person, "late"); !errors.Is(err, gate.ErrNotPending) {
		t.Errorf("reject after approval: err = %v, want ErrNotPending", err)
	}
	if e.reset.executions() != 1 {
		t.Errorf("Execute ran %d times, want 1", e.reset.executions())
	}
}

func TestConcurrentApprovalsRunOnce(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	const callers = 16
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.approve(iv.ID, person, "")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	wins, losers := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, gate.ErrNotPending):
			losers++
		default:
			t.Errorf("unexpected error %v", err)
		}
	}
	if wins != 1 || losers != callers-1 || e.reset.executions() != 1 {
		t.Errorf("wins %d, ErrNotPending %d, executions %d; want 1, %d, 1", wins, losers, e.reset.executions(), callers-1)
	}
}

func TestApproveRecordsResultAfterCancel(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	ctx, cancel := context.WithCancel(context.Background())
	var executeCtxErr error
	e.reset.onExecute = func(c context.Context) {
		cancel()
		executeCtxErr = c.Err()
	}
	got, err := e.gate.Approve(ctx, iv.ID, person, "")
	if err != nil || got.Status != gate.StatusExecuted || executeCtxErr != nil {
		t.Errorf("got %q, %v; Execute's context error %v", got.Status, err, executeCtxErr)
	}
	stored, _ := e.gate.Get(context.Background(), iv.ID)
	if stored.Status != gate.StatusExecuted {
		t.Errorf("stored status = %q, want executed", stored.Status)
	}
}

func TestApprovePastExpiry(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	e.clock.Advance(15 * time.Minute)
	if _, err := e.approve(iv.ID, person, ""); !errors.Is(err, gate.ErrExpired) {
		t.Errorf("err = %v, want ErrExpired", err)
	}
	if _, err := e.approve(iv.ID, person, ""); !errors.Is(err, gate.ErrExpired) {
		t.Errorf("second try: err = %v, want ErrExpired", err)
	}
	if _, err := e.gate.Reject(context.Background(), iv.ID, person, "n"); !errors.Is(err, gate.ErrExpired) {
		t.Errorf("reject: err = %v, want ErrExpired", err)
	}
	if e.reset.executions() != 0 {
		t.Error("Execute was called")
	}
	stored, _ := e.store.Get(context.Background(), iv.ID)
	if stored.Status != gate.StatusExpired {
		t.Errorf("stored status = %q, want expired", stored.Status)
	}
}

func TestInterruptedApprovalFailsAfterGrace(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	ctx := context.Background()
	if err := e.store.Claim(ctx, iv.ID, "alice", "n", e.clock.Now(), uuid.New()); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(4 * time.Minute)
	if got, _ := e.gate.Get(ctx, iv.ID); got.Status != gate.StatusPending {
		t.Errorf("inside the grace: status = %q, want pending_approval", got.Status)
	}
	e.clock.Advance(time.Minute)
	got, _ := e.gate.Get(ctx, iv.ID)
	if got.Status != gate.StatusFailed || got.Outcome != "approval interrupted before the result was recorded; check the subject" {
		t.Errorf("got %q %q", got.Status, got.Outcome)
	}
}

func TestRejectRecordsDecision(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	e.clock.Advance(time.Minute)
	got, err := e.gate.Reject(context.Background(), iv.ID, person, "  not now ")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != gate.StatusRejected || got.DecidedBy != "alice" || got.DecisionNote != "not now" || got.ExecutedAt != nil {
		t.Errorf("got %+v", got)
	}
	if got.DecidedAt == nil || !got.DecidedAt.Equal(start.Add(time.Minute)) {
		t.Errorf("DecidedAt = %v", got.DecidedAt)
	}
	if e.reset.executions() != 0 {
		t.Error("Execute was called")
	}
	if next := e.propose(proposal("k2")); next.Status != gate.StatusPending {
		t.Errorf("after rejection: status %q, want pending_approval", next.Status)
	}
}

func TestRejectNeedsNoteAndPending(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	ctx := context.Background()
	for _, note := range []string{"", "   \t"} {
		if _, err := e.gate.Reject(ctx, iv.ID, person, note); !errors.Is(err, gate.ErrNoteRequired) {
			t.Errorf("note %q: err = %v, want ErrNoteRequired", note, err)
		}
	}
	if _, err := e.gate.Reject(ctx, iv.ID, person, strings.Repeat("n", 1001)); !errors.Is(err, gate.ErrInvalid) {
		t.Errorf("long note: err = %v, want ErrInvalid", err)
	}
	if got, _ := e.gate.Get(ctx, iv.ID); got.Status != gate.StatusPending {
		t.Errorf("status after refused rejections = %q", got.Status)
	}
	if _, err := e.gate.Reject(ctx, iv.ID, person, "no"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.gate.Reject(ctx, iv.ID, person, "again"); !errors.Is(err, gate.ErrNotPending) {
		t.Errorf("second rejection: err = %v, want ErrNotPending", err)
	}
	if _, err := e.gate.Reject(ctx, uuid.New(), person, "no"); !errors.Is(err, gate.ErrNotFound) {
		t.Errorf("unknown id: err = %v, want ErrNotFound", err)
	}
}

func TestEmptyPrincipalIDCannotDecide(t *testing.T) {
	for _, id := range []string{"", "   "} {
		e := newEnv(t)
		iv := e.pending("k")
		by := gate.Principal{ID: id, Role: gate.RolePerson}
		if _, err := e.approve(iv.ID, by, ""); !errors.Is(err, gate.ErrNoPrincipal) {
			t.Errorf("approve id %q: err = %v, want ErrNoPrincipal", id, err)
		}
		if _, err := e.gate.Reject(context.Background(), iv.ID, by, "n"); !errors.Is(err, gate.ErrNoPrincipal) {
			t.Errorf("reject id %q: err = %v, want ErrNoPrincipal", id, err)
		}
		if n := e.reset.executions(); n != 0 {
			t.Errorf("Execute ran %d times, want 0", n)
		}
		stored, _ := e.store.Get(context.Background(), iv.ID)
		if stored.Status != gate.StatusPending || stored.DecidedBy != "" {
			t.Errorf("stored %q decided by %q, want untouched pending", stored.Status, stored.DecidedBy)
		}
	}
}

// laterClock shows start until the first read after arm, then shows after.
type laterClock struct {
	mu    sync.Mutex
	reads int
	armed bool
	after time.Time
}

func (c *laterClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.armed {
		return start
	}
	c.reads++
	if c.reads == 1 {
		return start.Add(14 * time.Minute)
	}
	return c.after
}

func TestClaimAtExpiryIsExpired(t *testing.T) {
	for _, reject := range []bool{false, true} {
		clk := &laterClock{after: start.Add(15 * time.Minute)}
		store := gatetest.NewMemStore()
		kind := &fakeKind{name: "reset", current: gate.Observed{"state": "on"}}
		cfg := gate.Config{Actions: []gate.ActionKind{kind}, Principals: map[string]gate.Allow{"agent-1": {Actions: []gate.Kind{"reset"}}}}
		g, err := gate.New(store, clk, cfg)
		if err != nil {
			t.Fatal(err)
		}
		iv, err := g.Propose(context.Background(), agent, proposal("k"))
		if err != nil || iv.Status != gate.StatusPending {
			t.Fatalf("propose: %q, %v", iv.Status, err)
		}
		clk.armed = true // decidable reads 14 min in; the claim reads exactly ExpiresAt
		if reject {
			_, err = g.Reject(context.Background(), iv.ID, person, "n")
		} else {
			_, err = g.Approve(context.Background(), iv.ID, person, "")
		}
		if !errors.Is(err, gate.ErrExpired) {
			t.Errorf("reject=%v: err = %v, want ErrExpired", reject, err)
		}
		if kind.executions() != 0 {
			t.Errorf("reject=%v: Execute ran", reject)
		}
	}
}

func TestExecuteContextHasDeadline(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	var deadline time.Time
	var ok bool
	e.reset.onExecute = func(c context.Context) { deadline, ok = c.Deadline() }
	if _, err := e.approve(iv.ID, person, ""); err != nil {
		t.Fatal(err)
	}
	if !ok || deadline.After(start.Add(gate.ExecuteTimeout)) {
		t.Errorf("deadline %v (set %v), want at most %v", deadline, ok, start.Add(gate.ExecuteTimeout))
	}
}

func TestExecuteDeadlineExceededFails(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	e.reset.executeErr = context.DeadlineExceeded
	got, err := e.approve(iv.ID, person, "")
	if err != nil || got.Status != gate.StatusFailed || got.Outcome != "context deadline exceeded" {
		t.Errorf("got %q %q, %v; want failed %q", got.Status, got.Outcome, err, "context deadline exceeded")
	}
}

func TestExecuteTimeoutIsShorterThanGrace(t *testing.T) {
	if gate.ExecuteTimeout >= gate.ApprovalGrace {
		t.Errorf("ExecuteTimeout %v is not below ApprovalGrace %v", gate.ExecuteTimeout, gate.ApprovalGrace)
	}
	if gate.ExecuteTimeout != 2*time.Minute {
		t.Errorf("ExecuteTimeout = %v, want 2m", gate.ExecuteTimeout)
	}
}

// flakyEnv is newEnv with its gate over a store whose Complete fails fails times.
func flakyEnv(t *testing.T, fails int) (*env, *flakyStore) {
	e := newEnv(t)
	fs := &flakyStore{MemStore: e.store, completeFails: fails}
	g, err := gate.New(fs, e.clock, gate.Config{
		Actions:    []gate.ActionKind{e.reset},
		Principals: map[string]gate.Allow{"agent-1": {Actions: []gate.Kind{"reset"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	g.NoCompleteWait()
	e.gate = g
	return e, fs
}

func TestApproveRetriesCompleteAfterStoreError(t *testing.T) {
	e, fs := flakyEnv(t, 1)
	iv := e.pending("k")
	got, err := e.approve(iv.ID, person, "ok")
	if err != nil || got.Status != gate.StatusExecuted {
		t.Fatalf("got %q, %v; want executed", got.Status, err)
	}
	stored, _ := e.store.Get(context.Background(), iv.ID)
	if stored.Status != gate.StatusExecuted || e.reset.executions() != 1 || fs.completeCalls != 2 {
		t.Errorf("stored %q, %d executions, %d Complete calls; want executed, 1, 2", stored.Status, e.reset.executions(), fs.completeCalls)
	}
}

func TestApproveGivesUpAfterThreeCompleteAttempts(t *testing.T) {
	e, fs := flakyEnv(t, 10)
	iv := e.pending("k")
	if _, err := e.approve(iv.ID, person, "ok"); err == nil {
		t.Fatal("want the store error")
	}
	if fs.completeCalls != 3 || e.reset.executions() != 1 {
		t.Errorf("%d Complete calls, %d executions; want 3 and 1", fs.completeCalls, e.reset.executions())
	}
}

func TestRejectDoesNotDependOnComplete(t *testing.T) {
	e, fs := flakyEnv(t, 10)
	iv := e.pending("k")
	got, err := e.gate.Reject(context.Background(), iv.ID, person, "no")
	if err != nil || got.Status != gate.StatusRejected || fs.completeCalls != 0 {
		t.Errorf("got %q, %v after %d Complete calls; want rejected with none", got.Status, err, fs.completeCalls)
	}
}

func TestApproveRefusesWhenAllowListNoLongerPermits(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	g, err := gate.New(e.store, e.clock, gate.Config{
		Actions:    []gate.ActionKind{e.reset},
		Principals: map[string]gate.Allow{"agent-1": {Actions: nil}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := g.Approve(context.Background(), iv.ID, person, "ok")
	if err != nil || got.Status != gate.StatusRefused || !strings.Contains(got.Outcome, "not allowed") {
		t.Errorf("got %q %q, %v; want refused, not allowed", got.Status, got.Outcome, err)
	}
	if e.reset.executions() != 0 {
		t.Error("Execute was called")
	}
}

func TestApproveRefusesWhenKindCheckNowRefuses(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	e.reset.checkWhy = "amount over the new cap"
	got, err := e.approve(iv.ID, person, "ok")
	if err != nil || got.Status != gate.StatusRefused || got.Outcome != "amount over the new cap" {
		t.Errorf("got %q %q, %v; want refused with the check's reason", got.Status, got.Outcome, err)
	}
	if e.reset.executions() != 0 {
		t.Error("Execute was called")
	}
}

func TestApproveAcceptsAResultCommittedByALostReply(t *testing.T) {
	e := newEnv(t)
	ls := &lostReplyStore{MemStore: e.store}
	e = envOver2(t, e, ls)
	iv := e.pending("k")
	got, err := e.approve(iv.ID, person, "ok")
	if err != nil || got.Status != gate.StatusExecuted {
		t.Fatalf("got %q, %v; want the committed executed row", got.Status, err)
	}
	if ls.calls != 2 || e.reset.executions() != 1 {
		t.Errorf("%d Complete calls, %d executions; want 2 and 1", ls.calls, e.reset.executions())
	}
}

var errReset = errors.New("connection reset")

func TestApproveRunsAfterALostClaimReply(t *testing.T) {
	e := newEnv(t)
	cs := &lostClaimStore{MemStore: e.store, lose: func(int) (bool, error) { return true, errReset }}
	e = envOver2(t, e, cs)
	iv := e.pending("k")
	got, err := e.approve(iv.ID, person, "ok")
	if err != nil || got.Status != gate.StatusExecuted || got.DecidedBy != "alice" {
		t.Fatalf("got %q by %q, %v; want executed by alice", got.Status, got.DecidedBy, err)
	}
	if cs.claimCalls() != 1 || e.reset.executions() != 1 || e.reset.decider[0] != "alice" {
		t.Errorf("%d claims, %d executions, deciders %v; want 1, 1, [alice]", cs.claimCalls(), e.reset.executions(), e.reset.decider)
	}
	if _, err := e.approve(iv.ID, person, "again"); !errors.Is(err, gate.ErrNotPending) {
		t.Errorf("approving again = %v, want ErrNotPending", err)
	}
	if e.reset.executions() != 1 {
		t.Errorf("%d executions after approving again, want 1", e.reset.executions())
	}
}

func TestApproveKeepsTheErrorOfAClaimThatDidNotCommit(t *testing.T) {
	e := newEnv(t)
	cs := &lostClaimStore{MemStore: e.store, lose: func(int) (bool, error) { return false, errReset }}
	e = envOver2(t, e, cs)
	iv := e.pending("k")
	if _, err := e.approve(iv.ID, person, "ok"); !errors.Is(err, errReset) {
		t.Fatalf("err = %v, want the store's error", err)
	}
	stored, _ := e.store.Get(context.Background(), iv.ID)
	if e.reset.executions() != 0 || stored.DecidedBy != "" || stored.Status != gate.StatusPending {
		t.Errorf("%d executions, row %q decided by %q; want 0 and an unclaimed pending row", e.reset.executions(), stored.Status, stored.DecidedBy)
	}
}

func TestApproveRefusesWhenAnotherPersonClaimedFirst(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k")
	// bob's claim lands between carol's check and her claim, whose own call then fails plainly.
	cs := &lostClaimStore{MemStore: e.store, lose: func(int) (bool, error) {
		if err := e.store.Claim(context.Background(), iv.ID, "bob", "n", e.clock.Now(), uuid.New()); err != nil {
			t.Error(err)
		}
		return false, errReset
	}}
	e = envOver2(t, e, cs)
	carol := gate.Principal{ID: "carol", Role: gate.RolePerson}
	if _, err := e.approve(iv.ID, carol, "ok"); !errors.Is(err, gate.ErrNotPending) {
		t.Errorf("err = %v, want ErrNotPending", err)
	}
	if e.reset.executions() != 0 {
		t.Errorf("%d executions, want 0: bob's claim is bob's to run", e.reset.executions())
	}
}

func TestConcurrentApprovalsRunTheActionOnce(t *testing.T) {
	e := newEnv(t)
	// Every other claim commits and loses its reply; the rest fail plainly without committing.
	cs := &lostClaimStore{MemStore: e.store, lose: func(call int) (bool, error) {
		if call%3 == 0 {
			return false, errReset
		}
		return true, errReset
	}}
	e = envOver2(t, e, cs)
	iv := e.pending("k")
	const approvers = 20
	var wg sync.WaitGroup
	results := make(chan gate.Intervention, approvers)
	errs := make(chan error, approvers)
	for i := 0; i < approvers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			by := gate.Principal{ID: fmt.Sprintf("p%d", i), Role: gate.RolePerson}
			got, err := e.approve(iv.ID, by, "ok")
			if err != nil {
				errs <- err
				return
			}
			results <- got
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if !errors.Is(err, gate.ErrNotPending) && !errors.Is(err, errReset) {
			t.Errorf("unexpected error %v", err)
		}
	}
	if e.reset.executions() != 1 {
		t.Fatalf("%d executions, want 1", e.reset.executions())
	}
	stored, _ := e.store.Get(context.Background(), iv.ID)
	if stored.DecidedBy != e.reset.decider[0] {
		t.Errorf("recorded decider %q, executor's decider %q; want the same", stored.DecidedBy, e.reset.decider[0])
	}
	for got := range results {
		if got.DecidedBy != stored.DecidedBy {
			t.Errorf("a caller got decider %q, want %q", got.DecidedBy, stored.DecidedBy)
		}
	}
}

func TestApproveRunsWhenTheRequestIsCanceledAfterTheClaim(t *testing.T) {
	e := newEnv(t)
	cs := &lostClaimStore{MemStore: e.store, lose: func(int) (bool, error) { return true, context.Canceled }}
	e = envOver2(t, e, cs)
	iv := e.pending("k")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := e.gate.Approve(ctx, iv.ID, person, "ok")
	if err != nil || got.Status != gate.StatusExecuted {
		t.Fatalf("got %q, %v; want executed", got.Status, err)
	}
	stored, _ := e.store.Get(context.Background(), iv.ID)
	if stored.Status != gate.StatusExecuted || e.reset.executions() != 1 {
		t.Errorf("row %q, %d executions; want executed and 1", stored.Status, e.reset.executions())
	}
}

func TestApproveKeepsTheErrorWhenTheClaimCannotBeReRead(t *testing.T) {
	e := newEnv(t)
	cs := &lostClaimStore{MemStore: e.store, getErr: errors.New("db down"),
		lose: func(int) (bool, error) { return true, errReset }}
	e = envOver2(t, e, cs)
	iv := e.pending("k")
	if _, err := e.approve(iv.ID, person, "ok"); !errors.Is(err, errReset) {
		t.Fatalf("err = %v, want the claim's error", err)
	}
	stored, _ := e.store.Get(context.Background(), iv.ID)
	if e.reset.executions() != 0 || stored.Status != gate.StatusPending || stored.DecidedBy != "alice" {
		t.Errorf("%d executions, row %q decided by %q; want 0 and a claimed pending row", e.reset.executions(), stored.Status, stored.DecidedBy)
	}
}

func TestApproveDoesNotRetryInvalidComplete(t *testing.T) {
	e := newEnv(t)
	is := &invalidStore{MemStore: e.store}
	e = envOver2(t, e, is)
	iv := e.pending("k")
	if _, err := e.approve(iv.ID, person, "ok"); !errors.Is(err, gate.ErrInvalid) || is.calls != 1 {
		t.Errorf("err = %v after %d calls; want ErrInvalid after 1", err, is.calls)
	}
}

// envOver2 is e with its gate rebuilt over st.
func envOver2(t *testing.T, e *env, st gate.Store) *env {
	t.Helper()
	g, err := gate.New(st, e.clock, gate.Config{
		Actions:    []gate.ActionKind{e.reset},
		Principals: map[string]gate.Allow{"agent-1": {Actions: []gate.Kind{"reset"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	g.NoCompleteWait()
	e.gate = g
	return e
}

// lateClaimEnv is a gate whose first claim commits, then runs stage, then returns reply.
func lateClaimEnv(t *testing.T, reply error, stage func(e *env)) (*env, gate.Intervention) {
	t.Helper()
	e := newEnv(t)
	cs := &lostClaimStore{MemStore: e.store, lose: func(call int) (bool, error) {
		if call == 1 {
			return true, reply
		}
		return true, nil
	}}
	cs.afterCommit = func(call int) {
		if call == 1 {
			stage(e)
		}
	}
	e = envOver2(t, e, cs)
	return e, e.pending("k")
}

func TestApproveDoesNotRunARowExpireDueFailed(t *testing.T) {
	var second gate.Intervention
	e, iv := lateClaimEnv(t, errReset, func(e *env) {
		e.clock.Advance(6 * time.Minute)
		if err := e.store.ExpireDue(context.Background(), e.clock.Now()); err != nil {
			t.Error(err)
		}
		second = e.propose(proposal("k2"))
		if _, err := e.approve(second.ID, gate.Principal{ID: "bob", Role: gate.RolePerson}, "ok"); err != nil {
			t.Error(err)
		}
	})
	got, err := e.approve(iv.ID, person, "ok")
	if err != nil || got.ID != iv.ID || got.Status != gate.StatusFailed || got.Outcome != gate.InterruptedOutcome {
		t.Fatalf("got %q %q, %v; want the row failed as interrupted", got.Status, got.Outcome, err)
	}
	if e.reset.executions() != 1 || e.reset.executed[0].ID != second.ID {
		t.Errorf("%d executions; want only the second proposal's", e.reset.executions())
	}
}

func TestApproveDoesNotRunAClaimConfirmedTooLate(t *testing.T) {
	for name, reply := range map[string]error{"lost reply": errReset, "late success": nil} {
		t.Run(name, func(t *testing.T) {
			e, iv := lateClaimEnv(t, reply, func(e *env) { e.clock.Advance(4 * time.Minute) })
			got, err := e.approve(iv.ID, person, "ok")
			if err != nil || got.Status != gate.StatusFailed || got.Outcome != gate.LateOutcome {
				t.Fatalf("got %q %q, %v; want failed as late", got.Status, got.Outcome, err)
			}
			if e.reset.executions() != 0 {
				t.Errorf("%d executions, want 0", e.reset.executions())
			}
			e.pending("k2")
		})
	}
}

func TestApproveLeavesAClaimThatCommitsAfterTheReReadForExpireDue(t *testing.T) {
	e := newEnv(t)
	cs := &lostClaimStore{MemStore: e.store, lose: func(int) (bool, error) { return false, errReset }}
	e = envOver2(t, e, cs)
	iv := e.pending("k")
	if _, err := e.approve(iv.ID, person, "ok"); !errors.Is(err, errReset) {
		t.Fatalf("approve err = %v, want the claim's error", err)
	}
	// The claim commits only now, after the gate's re-read found none.
	if err := e.store.Claim(context.Background(), iv.ID, person.ID, "ok", e.clock.Now(), uuid.New()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.approve(iv.ID, person, "ok"); !errors.Is(err, gate.ErrNotPending) {
		t.Errorf("approving again = %v, want ErrNotPending", err)
	}
	if e.reset.executions() != 0 {
		t.Errorf("%d executions, want 0", e.reset.executions())
	}
	e.clock.Advance(6 * time.Minute)
	if err := e.store.ExpireDue(context.Background(), e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := e.store.Get(context.Background(), iv.ID)
	if err != nil || got.Status != gate.StatusFailed || got.Outcome != gate.InterruptedOutcome {
		t.Fatalf("row = %q %q, %v; want failed as interrupted", got.Status, got.Outcome, err)
	}
	e.pending("k2")
}

func TestApproveRunsAClaimConfirmedJustInTime(t *testing.T) {
	e, iv := lateClaimEnv(t, errReset, func(e *env) { e.clock.Advance(2*time.Minute + 59*time.Second) })
	got, err := e.approve(iv.ID, person, "ok")
	if err != nil || got.Status != gate.StatusExecuted || e.reset.executions() != 1 {
		t.Fatalf("got %q, %v, %d executions; want executed once", got.Status, err, e.reset.executions())
	}
}

func TestApproveReturnsTheRowWhenExpireDueWinsTheLateCompletion(t *testing.T) {
	e := newEnv(t)
	cs := &lateCompleteStore{MemStore: e.store, clock: e.clock}
	e = envOver2(t, e, cs)
	iv := e.pending("k")
	cs.advance = 6 * time.Minute
	got, err := e.approve(iv.ID, person, "ok")
	if err != nil || got.Status != gate.StatusFailed || got.Outcome != gate.InterruptedOutcome || e.reset.executions() != 0 {
		t.Fatalf("got %q %q, %v, %d executions; want interrupted row, nothing run", got.Status, got.Outcome, err, e.reset.executions())
	}
}
