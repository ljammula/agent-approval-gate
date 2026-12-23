package gate_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
)

func TestProposeRejectsNonAgents(t *testing.T) {
	e := newEnv(t)
	cases := map[string]gate.Principal{
		"person role":        {ID: "agent-1", Role: gate.RolePerson},
		"agent not in allow": {ID: "agent-9", Role: gate.RoleAgent},
		"empty role":         {ID: "agent-1"},
	}
	for name, by := range cases {
		if _, err := e.gate.Propose(context.Background(), by, proposal("k")); !errors.Is(err, gate.ErrNotAgent) {
			t.Errorf("%s: err = %v, want ErrNotAgent", name, err)
		}
	}
	if n := len(e.rows()); n != 0 {
		t.Errorf("%d rows stored, want none", n)
	}
}

func TestProposeStoresPending(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k1")
	if iv.ExpiresAt != start.Add(15*time.Minute) || iv.CreatedAt != start {
		t.Errorf("times = %v, %v; want %v, %v", iv.CreatedAt, iv.ExpiresAt, start, start.Add(15*time.Minute))
	}
	if iv.ProposedBy != "agent-1" || iv.Kind != "reset" || iv.Subject != (gate.Subject{Kind: "widget", ID: "w1"}) || iv.Args["mode"] != "soft" {
		t.Errorf("stored = %+v", iv)
	}
	got, err := e.gate.Get(context.Background(), iv.ID)
	if err != nil || got.Status != gate.StatusPending {
		t.Errorf("Get = %+v, %v", got, err)
	}
}

func TestProposeHonoursConfiguredTTL(t *testing.T) {
	e := newEnv(t)
	g, err := gate.New(e.store, e.clock, gate.Config{
		Actions: []gate.ActionKind{e.reset}, Principals: map[string]gate.Allow{"agent-1": {Actions: []gate.Kind{"reset"}}}, TTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	iv, err := g.Propose(context.Background(), agent, proposal("k"))
	if err != nil || iv.ExpiresAt != start.Add(time.Hour) {
		t.Errorf("ExpiresAt = %v, %v; want %v", iv.ExpiresAt, err, start.Add(time.Hour))
	}
}

func TestProposeInvalidShape(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n) }
	cases := map[string]func(p *gate.Proposal){
		"empty kind":               func(p *gate.Proposal) { p.Kind = "" },
		"empty subject kind":       func(p *gate.Proposal) { p.Subject.Kind = "" },
		"subject kind too long":    func(p *gate.Proposal) { p.Subject.Kind = long(33) },
		"subject kind upper case":  func(p *gate.Proposal) { p.Subject.Kind = "Widget" },
		"subject kind leading num": func(p *gate.Proposal) { p.Subject.Kind = "1widget" },
		"subject kind with dash":   func(p *gate.Proposal) { p.Subject.Kind = "wid-get" },
		"empty subject id":         func(p *gate.Proposal) { p.Subject.ID = "" },
		"subject id too long":      func(p *gate.Proposal) { p.Subject.ID = long(101) },
		"subject id bad utf8":      func(p *gate.Proposal) { p.Subject.ID = "w\xff" },
		"subject id NUL":           func(p *gate.Proposal) { p.Subject.ID = "w\x00" },
		"kind NUL":                 func(p *gate.Proposal) { p.Kind = "re\x00set" },
		"kind bad utf8":            func(p *gate.Proposal) { p.Kind = "re\xffset" },
		"kind too long":            func(p *gate.Proposal) { p.Kind = gate.Kind(long(65)) },
		"kind upper case":          func(p *gate.Proposal) { p.Kind = "Reset" },
		"empty client key":         func(p *gate.Proposal) { p.ClientKey = "" },
		"client key too long":      func(p *gate.Proposal) { p.ClientKey = long(201) },
		"client key bad utf8":      func(p *gate.Proposal) { p.ClientKey = "k\xff" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			p := proposal("k")
			mutate(&p)
			if _, err := e.gate.Propose(context.Background(), agent, p); !errors.Is(err, gate.ErrInvalid) {
				t.Errorf("err = %v, want ErrInvalid", err)
			}
			if n := len(e.rows()); n != 0 {
				t.Errorf("%d rows stored, want none", n)
			}
		})
	}
}

func TestProposeLimitsAreInclusive(t *testing.T) {
	e := newEnv(t)
	p := proposal("k")
	p.Subject = gate.Subject{Kind: "w" + strings.Repeat("_", 31), ID: strings.Repeat("a", 100)}
	p.ClientKey = strings.Repeat("k", 200)
	p.Reason = strings.Repeat("é", 500)
	p.Evidence = make([]string, 10)
	for i := range p.Evidence {
		p.Evidence[i] = strings.Repeat("é", 300)
	}
	p.Expect = map[string]string{strings.Repeat("k", 64): strings.Repeat("v", 200)}
	if iv := e.propose(p); iv.Status != gate.StatusPending {
		t.Errorf("status = %q (%s), want pending_approval", iv.Status, iv.Outcome)
	}
}

func TestProposeDenied(t *testing.T) {
	bigArgs := map[string]any{"blob": strings.Repeat("x", 4097)}
	manyArgs := map[string]any{}
	for i := 0; i < 21; i++ {
		manyArgs[string(rune('a'+i))] = i
	}
	manyExpect := map[string]string{}
	for i := 0; i < 11; i++ {
		manyExpect[string(rune('a'+i))] = "v"
	}
	manyEvidence := make([]string, 11)
	for i := range manyEvidence {
		manyEvidence[i] = "e"
	}
	cases := []struct {
		name   string
		mutate func(p *gate.Proposal)
		reason string
	}{
		{"unknown kind", func(p *gate.Proposal) { p.Kind = "launch" }, `unknown action kind "launch"`},
		{"kind outside allow", func(p *gate.Proposal) { p.Kind = "pause" }, `action kind "pause" not allowed for this agent`},
		{"empty reason", func(p *gate.Proposal) { p.Reason = "   " }, "reason must be 1 to 500 characters"},
		{"long reason", func(p *gate.Proposal) { p.Reason = strings.Repeat("é", 501) }, "reason must be 1 to 500 characters"},
		{"bad utf8 reason", func(p *gate.Proposal) { p.Reason = "a\xff" }, "reason must be valid text without NUL bytes"},
		{"no evidence", func(p *gate.Proposal) { p.Evidence = nil }, "evidence must have 1 to 10 items"},
		{"too much evidence", func(p *gate.Proposal) { p.Evidence = manyEvidence }, "evidence must have 1 to 10 items"},
		{"blank evidence", func(p *gate.Proposal) { p.Evidence = []string{" "} }, "each evidence item must be 1 to 300 characters"},
		{"long evidence", func(p *gate.Proposal) { p.Evidence = []string{strings.Repeat("e", 301)} }, "each evidence item must be 1 to 300 characters"},
		{"NUL evidence", func(p *gate.Proposal) { p.Evidence = []string{"a\x00"} }, "evidence must be valid text without NUL bytes"},
		{"empty expect", func(p *gate.Proposal) { p.Expect = nil }, "expect must have 1 to 10 keys"},
		{"too many expect keys", func(p *gate.Proposal) { p.Expect = manyExpect }, "expect must have 1 to 10 keys"},
		{"long expect key", func(p *gate.Proposal) { p.Expect = map[string]string{strings.Repeat("k", 65): "v"} }, "each expect key must be 1 to 64 characters"},
		{"empty expect key", func(p *gate.Proposal) { p.Expect = map[string]string{"": "v"} }, "each expect key must be 1 to 64 characters"},
		{"long expect value", func(p *gate.Proposal) { p.Expect = map[string]string{"k": strings.Repeat("v", 201)} }, "each expect value must be at most 200 characters"},
		{"bad utf8 expect", func(p *gate.Proposal) { p.Expect = map[string]string{"k": "\xff"} }, "expect must be valid text without NUL bytes"},
		{"too many args", func(p *gate.Proposal) { p.Args = manyArgs }, "args must have at most 20 keys"},
		{"big args", func(p *gate.Proposal) { p.Args = bigArgs }, "args must encode to at most 4096 bytes"},
		{"bad utf8 args", func(p *gate.Proposal) { p.Args = map[string]any{"k": []any{"\xff"}} }, "args must be valid text without NUL bytes"},
		{"unencodable args", func(p *gate.Proposal) { p.Args = map[string]any{"k": make(chan int)} }, "args must be encodable as JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			p := proposal("k")
			tc.mutate(&p)
			iv := e.propose(p)
			if iv.Status != gate.StatusDenied || iv.Outcome != tc.reason {
				t.Errorf("status %q outcome %q; want denied %q", iv.Status, iv.Outcome, tc.reason)
			}
			if iv.Args != nil {
				t.Errorf("denied row kept Args %v", iv.Args)
			}
			if rows := e.rows(); len(rows) != 1 || rows[0].ID != iv.ID {
				t.Errorf("rows = %d, want the denied one stored", len(rows))
			}
		})
	}
}

func TestProposeDeniedByKindCheck(t *testing.T) {
	e := newEnv(t)
	e.reset.checkWhy = "target is protected"
	iv := e.propose(proposal("k"))
	if iv.Status != gate.StatusDenied || iv.Outcome != "target is protected" || iv.Args != nil {
		t.Errorf("got %q %q args %v", iv.Status, iv.Outcome, iv.Args)
	}
}

func TestProposeDeniedWhenSubjectMissing(t *testing.T) {
	e := newEnv(t)
	e.reset.anchorErr = gate.ErrSubjectNotFound
	iv := e.propose(proposal("k"))
	if iv.Status != gate.StatusDenied || iv.Outcome != "subject not found" || iv.Args != nil {
		t.Errorf("got %q %q args %v", iv.Status, iv.Outcome, iv.Args)
	}
}

func TestProposeAnchorErrorStoresNothing(t *testing.T) {
	e := newEnv(t)
	boom := errors.New("backend down")
	e.reset.anchorErr = boom
	if _, err := e.gate.Propose(context.Background(), agent, proposal("k")); !errors.Is(err, boom) {
		t.Errorf("err = %v, want the anchor error", err)
	}
	if n := len(e.rows()); n != 0 {
		t.Errorf("%d rows stored, want none", n)
	}
}

func TestProposeUsesAnchoredArgs(t *testing.T) {
	e := newEnv(t)
	e.reset.anchorArgs = map[string]any{"mode": "anchored"}
	if iv := e.pending("k"); iv.Args["mode"] != "anchored" {
		t.Errorf("Args = %v, want the anchored ones", iv.Args)
	}
}

func TestDeniedRowIsScrubbedAndCut(t *testing.T) {
	e := newEnv(t)
	p := proposal("k")
	p.Reason = "a\xffb\x00c" + strings.Repeat("é", 600)
	evidence := make([]string, 12)
	for i := range evidence {
		evidence[i] = "e\x00" + strings.Repeat("x", 400)
	}
	p.Evidence = evidence
	p.Expect = map[string]string{"k\xff": "v\x00" + strings.Repeat("y", 300)}
	iv := e.propose(p)
	if iv.Status != gate.StatusDenied {
		t.Fatalf("status = %q", iv.Status)
	}
	if !strings.HasPrefix(iv.Reason, "a�bc") || len([]rune(iv.Reason)) != 500 {
		t.Errorf("reason = %q (%d runes)", iv.Reason[:12], len([]rune(iv.Reason)))
	}
	if len(iv.Evidence) != 10 || len([]rune(iv.Evidence[0])) != 300 || strings.ContainsRune(iv.Evidence[0], 0) {
		t.Errorf("evidence = %d items, first %d runes", len(iv.Evidence), len([]rune(iv.Evidence[0])))
	}
	if len(iv.Expect) != 1 || len([]rune(iv.Expect["k�"])) != 200 || !strings.HasPrefix(iv.Expect["k�"], "vyy") {
		t.Errorf("expect = %v", iv.Expect)
	}
	stored, _ := e.gate.Get(context.Background(), iv.ID)
	if stored.Reason != iv.Reason {
		t.Error("the stored reason differs from the returned one")
	}
}

func TestDeniedWhenSubjectHasPending(t *testing.T) {
	e := newEnv(t)
	first := e.pending("k1")
	second := e.propose(proposal("k2"))
	if second.Status != gate.StatusDenied || second.Outcome != "subject already has a pending intervention" {
		t.Errorf("got %q %q", second.Status, second.Outcome)
	}
	if second.Args["mode"] != "soft" {
		t.Errorf("a proposal denied after anchoring keeps its Args, got %v", second.Args)
	}
	other := proposal("k3")
	other.Subject.ID = "w2"
	if iv := e.propose(other); iv.Status != gate.StatusPending {
		t.Errorf("another subject: status %q, want pending_approval", iv.Status)
	}
	if got, _ := e.gate.Get(context.Background(), first.ID); got.Status != gate.StatusPending {
		t.Errorf("first status = %q", got.Status)
	}
}

func TestDeniedOnPendingRace(t *testing.T) {
	e := newEnv(t)
	rs := &raceStore{MemStore: e.store}
	g, err := gate.New(rs, e.clock, gate.Config{Actions: []gate.ActionKind{e.reset}, Principals: map[string]gate.Allow{"agent-1": {Actions: []gate.Kind{"reset"}}}})
	if err != nil {
		t.Fatal(err)
	}
	rs.before = func() {
		other := gate.Intervention{ID: newID(), Kind: "reset", Subject: gate.Subject{Kind: "widget", ID: "w1"}, Status: gate.StatusPending, ProposedBy: "agent-2", ClientKey: "rival", CreatedAt: start, ExpiresAt: start.Add(time.Hour)}
		if err := e.store.Create(context.Background(), other); err != nil {
			t.Error(err)
		}
	}
	iv, err := g.Propose(context.Background(), agent, proposal("k"))
	if err != nil || iv.Status != gate.StatusDenied || iv.Outcome != "subject already has a pending intervention" {
		t.Errorf("got %q %q, %v; want denied on the race", iv.Status, iv.Outcome, err)
	}
}

func TestProposeIdempotency(t *testing.T) {
	e := newEnv(t)
	first := e.pending("k1")
	again := e.propose(proposal("k1"))
	if again.ID != first.ID || len(e.rows()) != 1 {
		t.Errorf("retry returned %v with %d rows; want %v and 1", again.ID, len(e.rows()), first.ID)
	}
	otherSubject := proposal("k1")
	otherSubject.Subject.ID = "w2"
	otherKind := proposal("k1")
	otherKind.Kind = "pause"
	for name, p := range map[string]gate.Proposal{"other subject": otherSubject, "other kind": otherKind} {
		if _, err := e.gate.Propose(context.Background(), agent, p); !errors.Is(err, gate.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestProposeKeyReuseWithOtherArgsIsInvalid(t *testing.T) {
	e := newEnv(t)
	first := proposal("k")
	first.Args = map[string]any{"amount": 2000}
	orig := e.propose(first)
	other := proposal("k")
	other.Args = map[string]any{"amount": 20000}
	if _, err := e.gate.Propose(context.Background(), agent, other); !errors.Is(err, gate.ErrInvalid) {
		t.Errorf("other args: err = %v, want ErrInvalid", err)
	}
	expect := proposal("k")
	expect.Args = first.Args
	expect.Expect = map[string]string{"state": "off"}
	if _, err := e.gate.Propose(context.Background(), agent, expect); !errors.Is(err, gate.ErrInvalid) {
		t.Errorf("other expect: err = %v, want ErrInvalid", err)
	}
	retry := proposal("k")
	retry.Args = map[string]any{"amount": 2000}
	retry.Reason = "stuck again, rewritten by a retried run"
	retry.Evidence = []string{"other evidence"}
	if got := e.propose(retry); got.ID != orig.ID {
		t.Errorf("retry with another reason returned %v, want the original %v", got.ID, orig.ID)
	}
}

func TestProposeDuplicateKeyRaceReturnsWinner(t *testing.T) {
	e := newEnv(t)
	rs := &raceStore{MemStore: e.store}
	g, err := gate.New(rs, e.clock, gate.Config{Actions: []gate.ActionKind{e.reset}, Principals: map[string]gate.Allow{"agent-1": {Actions: []gate.Kind{"reset"}}}})
	if err != nil {
		t.Fatal(err)
	}
	var winner gate.Intervention
	rs.before = func() { winner = e.pending("k") }
	iv, err := g.Propose(context.Background(), agent, proposal("k"))
	if err != nil || iv.ID != winner.ID {
		t.Errorf("got %v, %v; want the winner %v", iv.ID, err, winner.ID)
	}
	if n := len(e.rows()); n != 1 {
		t.Errorf("%d rows, want 1", n)
	}
}

func TestProposeDuplicateKeyRaceForAnotherSubjectIsInvalid(t *testing.T) {
	e := newEnv(t)
	rs := &raceStore{MemStore: e.store}
	g, _ := gate.New(rs, e.clock, gate.Config{Actions: []gate.ActionKind{e.reset}, Principals: map[string]gate.Allow{"agent-1": {Actions: []gate.Kind{"reset"}}}})
	rs.before = func() {
		p := proposal("k")
		p.Subject.ID = "w2"
		e.propose(p)
	}
	if _, err := g.Propose(context.Background(), agent, proposal("k")); !errors.Is(err, gate.ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid", err)
	}
}

func TestNewRejectsBadConfig(t *testing.T) {
	e := newEnv(t)
	dup := gate.Config{Actions: []gate.ActionKind{e.reset, &fakeKind{name: "reset"}}}
	if _, err := gate.New(e.store, e.clock, dup); err == nil {
		t.Error("duplicate kind names: err = nil")
	}
	unknown := gate.Config{Actions: []gate.ActionKind{e.reset}, Principals: map[string]gate.Allow{"agent-1": {Actions: []gate.Kind{"launch"}}}}
	if _, err := gate.New(e.store, e.clock, unknown); err == nil {
		t.Error("allow naming an unknown kind: err = nil")
	}
}

func TestExpiryShowsInGetAndListAndFreesSubject(t *testing.T) {
	e := newEnv(t)
	iv := e.pending("k1")
	e.clock.Advance(15 * time.Minute)
	got, err := e.gate.Get(context.Background(), iv.ID)
	if err != nil || got.Status != gate.StatusExpired {
		t.Errorf("Get = %q, %v; want expired", got.Status, err)
	}
	rows, _ := e.gate.List(context.Background(), gate.Filter{Status: gate.StatusExpired})
	if len(rows) != 1 {
		t.Errorf("List expired = %d rows, want 1", len(rows))
	}
	if next := e.propose(proposal("k2")); next.Status != gate.StatusPending {
		t.Errorf("after expiry: status %q (%s), want pending_approval", next.Status, next.Outcome)
	}
}

func TestGetUnknown(t *testing.T) {
	e := newEnv(t)
	if _, err := e.gate.Get(context.Background(), uuid.New()); !errors.Is(err, gate.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestListFiltersOrderAndLimit(t *testing.T) {
	e := newEnv(t)
	var ids []uuid.UUID
	for _, id := range []string{"w1", "w2", "w3"} {
		p := proposal("k" + id)
		p.Subject.ID = id
		ids = append(ids, e.propose(p).ID)
		e.clock.Advance(time.Minute)
	}
	ctx := context.Background()
	rows, _ := e.gate.List(ctx, gate.Filter{})
	if len(rows) != 3 || rows[0].ID != ids[2] || rows[2].ID != ids[0] {
		t.Errorf("not newest first: %v", rows)
	}
	w2 := gate.Subject{Kind: "widget", ID: "w2"}
	checks := map[string]struct {
		f    gate.Filter
		want int
	}{
		"status":      {gate.Filter{Status: gate.StatusPending}, 3},
		"other state": {gate.Filter{Status: gate.StatusDenied}, 0},
		"kind":        {gate.Filter{Kind: "pause"}, 0},
		"subject":     {gate.Filter{Subject: &w2}, 1},
		"proposer":    {gate.Filter{ProposedBy: "agent-1"}, 3},
		"no proposer": {gate.Filter{ProposedBy: "agent-2"}, 0},
		"since":       {gate.Filter{Since: start.Add(time.Minute)}, 2},
		"until":       {gate.Filter{Until: start.Add(time.Minute)}, 1},
		"limit":       {gate.Filter{Limit: 2}, 2},
		"limit zero":  {gate.Filter{Limit: 0}, 3},
		"limit big":   {gate.Filter{Limit: 100000}, 3},
	}
	for name, c := range checks {
		got, err := e.gate.List(ctx, c.f)
		if err != nil || len(got) != c.want {
			t.Errorf("%s: %d rows, %v; want %d", name, len(got), err, c.want)
		}
	}
}

func TestListUsesMaxListForBadLimits(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 205; i++ {
		p := proposal(uuid.NewString())
		p.Subject.ID = uuid.NewString()
		e.propose(p)
	}
	for _, limit := range []int{0, -4, 201, 9999} {
		got, err := e.gate.List(context.Background(), gate.Filter{Limit: limit})
		if err != nil || len(got) != 200 {
			t.Errorf("limit %d: %d rows, %v; want 200", limit, len(got), err)
		}
	}
	if got, _ := e.gate.List(context.Background(), gate.Filter{Limit: 200}); len(got) != 200 {
		t.Errorf("limit 200: %d rows", len(got))
	}
}

var _ gate.Clock = (*gatetest.FixedClock)(nil)

func TestProposeKindAtLimitIsValid(t *testing.T) {
	e := newEnv(t)
	p := proposal("k")
	p.Kind = gate.Kind(strings.Repeat("a", 64))
	iv, err := e.gate.Propose(context.Background(), agent, p)
	if err != nil || iv.Status != gate.StatusDenied {
		t.Errorf("got %q, %v; want a denied row (unknown kind), no error", iv.Status, err)
	}
}

func TestProposeNeedsPrincipalID(t *testing.T) {
	for _, id := range []string{"", "  \t"} {
		e := newEnv(t)
		_, err := e.gate.Propose(context.Background(), gate.Principal{ID: id, Role: gate.RoleAgent}, proposal("k"))
		if !errors.Is(err, gate.ErrNoPrincipal) {
			t.Errorf("id %q: err = %v, want ErrNoPrincipal", id, err)
		}
		if n := len(e.rows()); n != 0 {
			t.Errorf("%d rows stored, want none", n)
		}
	}
}

func TestNewRejectsEmptyPrincipalID(t *testing.T) {
	e := newEnv(t)
	cfg := gate.Config{Actions: []gate.ActionKind{e.reset}, Principals: map[string]gate.Allow{"": {Actions: []gate.Kind{"reset"}}}}
	if _, err := gate.New(e.store, e.clock, cfg); err == nil {
		t.Error("empty principal id: err = nil")
	}
}

func TestDeniedOutcomeIsCut(t *testing.T) {
	e := newEnv(t)
	e.reset.checkWhy = strings.Repeat("é", 1500)
	iv := e.propose(proposal("k"))
	if iv.Status != gate.StatusDenied || iv.Outcome != strings.Repeat("é", 1000) {
		t.Errorf("status %q, outcome %d runes; want denied and 1000 runes", iv.Status, len([]rune(iv.Outcome)))
	}
}

func TestProposeKeyRaceWinnerWithOtherArgsIsInvalid(t *testing.T) {
	e := newEnv(t)
	first := proposal("k")
	first.Args = map[string]any{"amount": 2000}
	e.propose(first)
	ls := &lateKeyStore{MemStore: e.store}
	g, err := gate.New(ls, e.clock, gate.Config{Actions: []gate.ActionKind{e.reset}, Principals: map[string]gate.Allow{"agent-1": {Actions: []gate.Kind{"reset"}}}})
	if err != nil {
		t.Fatal(err)
	}
	other := proposal("k")
	other.Args = map[string]any{"amount": 20000}
	if _, err := g.Propose(context.Background(), agent, other); !errors.Is(err, gate.ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid (key reused)", err)
	}
}

func TestProposeKeyRaceLostToADeniedWinnerReturnsIt(t *testing.T) {
	e := newEnv(t)
	e.reset.checkWhy = "target is protected"
	denied := e.propose(proposal("k"))
	e.reset.checkWhy = ""
	ls := &lateKeyStore{MemStore: e.store}
	g, err := gate.New(ls, e.clock, gate.Config{Actions: []gate.ActionKind{e.reset}, Principals: map[string]gate.Allow{"agent-1": {Actions: []gate.Kind{"reset"}}}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := g.Propose(context.Background(), agent, proposal("k"))
	if err != nil || got.ID != denied.ID || got.Status != gate.StatusDenied {
		t.Errorf("got %v %q, err %v; want the denied winner %v", got.ID, got.Status, err, denied.ID)
	}
}

func TestProposeDeniedWhenAnchorRefuses(t *testing.T) {
	e := newEnv(t)
	e.reset.anchorErr = gate.Refused("over the subject's limit")
	iv := e.propose(proposal("k"))
	if iv.Status != gate.StatusDenied || iv.Outcome != "over the subject's limit" || iv.Args != nil {
		t.Errorf("got %q %q args %v", iv.Status, iv.Outcome, iv.Args)
	}
}

func TestRepeatAfterAnchorChangedArgsReturnsFirstRow(t *testing.T) {
	sent := proposal("k")
	sent.Args = map[string]any{"amount": 1234}
	repeat := func(t *testing.T, e *env, first gate.Intervention) {
		t.Helper()
		got, err := e.gate.Propose(context.Background(), agent, sent)
		if err != nil || got.ID != first.ID || len(e.rows()) != 1 {
			t.Errorf("repeat = %v, %v with %d rows; want %v and 1", got.ID, err, len(e.rows()), first.ID)
		}
	}
	anchored := func(t *testing.T) (*env, gate.Intervention) {
		e := newEnv(t)
		e.reset.anchorArgs = map[string]any{"amount": 1200}
		return e, e.propose(sent)
	}
	t.Run("pending", func(t *testing.T) {
		e, first := anchored(t)
		repeat(t, e, first)
		if first.Args["amount"] != 1200 {
			t.Errorf("Args = %v, want the anchored ones", first.Args)
		}
	})
	t.Run("rejected", func(t *testing.T) {
		e, first := anchored(t)
		if _, err := e.gate.Reject(context.Background(), first.ID, person, "no"); err != nil {
			t.Fatal(err)
		}
		repeat(t, e, first)
	})
	t.Run("executed with the anchored args", func(t *testing.T) {
		e, first := anchored(t)
		if _, err := e.gate.Approve(context.Background(), first.ID, person, "ok"); err != nil {
			t.Fatal(err)
		}
		repeat(t, e, first)
		if e.reset.executions() != 1 || fmt.Sprint(e.reset.executed[0].Args["amount"]) != "1200" {
			t.Errorf("executed %v, want once with the anchored args", e.reset.executed)
		}
	})
	t.Run("expired", func(t *testing.T) {
		e, first := anchored(t)
		e.clock.Advance(100 * 24 * time.Hour)
		if _, err := e.gate.Get(context.Background(), first.ID); err != nil {
			t.Fatal(err)
		}
		repeat(t, e, first)
	})
	t.Run("anchor answers differently", func(t *testing.T) {
		e, first := anchored(t)
		e.reset.anchorArgs = map[string]any{"amount": 1300}
		repeat(t, e, first)
	})
	t.Run("anchor fails", func(t *testing.T) {
		e, first := anchored(t)
		e.reset.anchorErr = errors.New("boom")
		repeat(t, e, first)
	})
	t.Run("changed request is refused", func(t *testing.T) {
		e, _ := anchored(t)
		otherArgs, otherExpect, otherKind, otherSubject := sent, sent, sent, sent
		otherArgs.Args = map[string]any{"amount": 1235}
		otherExpect.Expect = map[string]string{"state": "off"}
		otherKind.Kind = "pause"
		otherSubject.Subject.ID = "w2"
		for name, p := range map[string]gate.Proposal{"args": otherArgs, "expect": otherExpect, "kind": otherKind, "subject": otherSubject} {
			if _, err := e.gate.Propose(context.Background(), agent, p); !errors.Is(err, gate.ErrInvalid) {
				t.Errorf("%s: err = %v, want ErrInvalid", name, err)
			}
		}
	})
}

func TestConcurrentIdenticalAnchoredProposalsGiveOneRow(t *testing.T) {
	e := newEnv(t)
	e.reset.anchorArgs = map[string]any{"amount": 1200}
	rs := &raceStore{MemStore: e.store}
	g, err := gate.New(rs, e.clock, gate.Config{Actions: []gate.ActionKind{e.reset}, Principals: map[string]gate.Allow{"agent-1": {Actions: []gate.Kind{"reset"}}}})
	if err != nil {
		t.Fatal(err)
	}
	p := proposal("k")
	p.Args = map[string]any{"amount": 1234}
	var winner gate.Intervention
	rs.before = func() {
		e.reset.anchorArgs = map[string]any{"amount": 1300}
		winner = e.propose(p)
	}
	iv, err := g.Propose(context.Background(), agent, p)
	if err != nil || iv.ID != winner.ID || len(e.rows()) != 1 {
		t.Errorf("got %v, %v with %d rows; want the winner %v and 1", iv.ID, err, len(e.rows()), winner.ID)
	}
}

func TestLegacyRowWithoutHashIsComparedOnStoredArgs(t *testing.T) {
	e := newEnv(t)
	p := proposal("k")
	legacy := gate.Intervention{ID: newID(), Kind: p.Kind, Subject: p.Subject, Args: p.Args, Expect: p.Expect, Status: gate.StatusPending, ProposedBy: "agent-1", ClientKey: "k", CreatedAt: start, ExpiresAt: start.Add(time.Hour)}
	if err := e.store.Create(context.Background(), legacy); err != nil {
		t.Fatal(err)
	}
	if got := e.propose(p); got.ID != legacy.ID {
		t.Errorf("repeat returned %v, want the legacy row %v", got.ID, legacy.ID)
	}
	p.Args = map[string]any{"mode": "hard"}
	if _, err := e.gate.Propose(context.Background(), agent, p); !errors.Is(err, gate.ErrInvalid) {
		t.Errorf("changed args: err = %v, want ErrInvalid", err)
	}
}
