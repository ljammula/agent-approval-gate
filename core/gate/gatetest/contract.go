package gatetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

var epoch = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

// RunStoreContract checks the behaviours every gate.Store must have. newStore returns an empty
// store for each call.
func RunStoreContract(t *testing.T, newStore func(t *testing.T) gate.Store) {
	t.Helper()
	cases := []struct {
		name string
		run  func(t *testing.T, s gate.Store)
	}{
		{"create conflicts", contractCreateConflicts},
		{"by key", contractByKey},
		{"pending for", contractPendingFor},
		{"get unknown", contractGetUnknown},
		{"claim once under concurrency", contractClaimOnce},
		{"claim rejects empty decider", contractClaimNeedsDecider},
		{"claim at or after expiry", contractClaimExpiry},
		{"reject", contractReject},
		{"reject races claim", contractRejectRacesClaim},
		{"complete", contractComplete},
		{"expire due", contractExpireDue},
		{"a claim expired at the grace is final", contractClaimAfterGrace},
		{"list sequence and filters", contractListFilters},
		{"list before", contractListBefore},
		{"list before with filters", contractBeforeFilters},
		{"list before unknown", contractUnknownBefore},
		{"list limit", contractListLimit},
		{"returned values are copies", contractCopies},
		{"values round-trip as JSON", contractRoundTrip},
		{"request hash round-trips", contractRequestHash},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, newStore(t)) })
	}
}

// row is a pending intervention about widget id, proposed by by under key, created at offset
// minutes after the epoch.
func row(by, key, id string, offset int) gate.Intervention {
	created := epoch.Add(time.Duration(offset) * time.Minute)
	return gate.Intervention{
		ID: uuid.New(), Kind: "reset", Subject: gate.Subject{Kind: "widget", ID: id},
		Reason: "r", Evidence: []string{"e"}, Expect: map[string]string{"state": "on"},
		Args: map[string]any{"n": 1}, Status: gate.StatusPending,
		ProposedBy: by, ClientKey: key, CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute),
	}
}

func mustCreate(t *testing.T, s gate.Store, iv gate.Intervention) {
	t.Helper()
	if err := s.Create(context.Background(), iv); err != nil {
		t.Fatalf("Create: %v", err)
	}
}

func contractCreateConflicts(t *testing.T, s gate.Store) {
	ctx := context.Background()
	mustCreate(t, s, row("a1", "k1", "w1", 0))
	if err := s.Create(ctx, row("a1", "k1", "w2", 1)); !errors.Is(err, gate.ErrDuplicateKey) {
		t.Errorf("same proposer and key: got %v, want ErrDuplicateKey", err)
	}
	if err := s.Create(ctx, row("a2", "k1", "w2", 1)); err != nil {
		t.Errorf("same key, other proposer: got %v, want nil", err)
	}
	if err := s.Create(ctx, row("a3", "k3", "w1", 2)); !errors.Is(err, gate.ErrPendingExists) {
		t.Errorf("second pending on a subject: got %v, want ErrPendingExists", err)
	}
	denied := row("a3", "k4", "w1", 3)
	denied.Status = gate.StatusDenied
	if err := s.Create(ctx, denied); err != nil {
		t.Errorf("denied row on a subject with a pending one: got %v, want nil", err)
	}
	// A retry breaks both rules (same key, subject already pending): the key wins, so the gate
	// returns the existing intervention instead of denying the retry.
	if err := s.Create(ctx, row("a1", "k1", "w1", 4)); !errors.Is(err, gate.ErrDuplicateKey) {
		t.Errorf("same key and a pending subject: got %v, want ErrDuplicateKey", err)
	}
	reused := row("a4", "k5", "w9", 5)
	reused.ID = denied.ID
	if err := s.Create(ctx, reused); !errors.Is(err, gate.ErrInvalid) {
		t.Errorf("an id already stored: got %v, want ErrInvalid", err)
	}
}

func contractByKey(t *testing.T, s gate.Store) {
	ctx := context.Background()
	iv := row("a1", "k1", "w1", 0)
	mustCreate(t, s, iv)
	got, found, err := s.ByKey(ctx, "a1", "k1")
	if err != nil || !found || got.ID != iv.ID {
		t.Errorf("ByKey = %v, %v, %v; want the row", got.ID, found, err)
	}
	for _, miss := range [][2]string{{"a1", "other"}, {"a2", "k1"}} {
		if _, found, _ := s.ByKey(ctx, miss[0], miss[1]); found {
			t.Errorf("ByKey(%q, %q) found a row", miss[0], miss[1])
		}
	}
}

func contractPendingFor(t *testing.T, s gate.Store) {
	ctx := context.Background()
	iv := row("a1", "k1", "w1", 0)
	mustCreate(t, s, iv)
	got, found, err := s.PendingFor(ctx, iv.Subject)
	if err != nil || !found || got.ID != iv.ID {
		t.Errorf("PendingFor = %v, %v, %v; want the row", got.ID, found, err)
	}
	if _, found, _ := s.PendingFor(ctx, gate.Subject{Kind: "widget", ID: "w9"}); found {
		t.Error("PendingFor found a row for another subject")
	}
	if err := s.Claim(ctx, iv.ID, "p1", "", epoch, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Complete(ctx, iv.ID, gate.Completion{Status: gate.StatusRefused, At: epoch}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := s.PendingFor(ctx, iv.Subject); found {
		t.Error("PendingFor found a row that is no longer pending")
	}
}

func contractGetUnknown(t *testing.T, s gate.Store) {
	if _, err := s.Get(context.Background(), uuid.New()); !errors.Is(err, gate.ErrNotFound) {
		t.Errorf("Get unknown = %v, want ErrNotFound", err)
	}
}

func contractClaimOnce(t *testing.T, s gate.Store) {
	ctx := context.Background()
	iv := row("a1", "k1", "w1", 0)
	mustCreate(t, s, iv)
	if fresh, _ := s.Get(ctx, iv.ID); fresh.ClaimToken != uuid.Nil {
		t.Errorf("unclaimed row has claim token %v, want none", fresh.ClaimToken)
	}
	const callers = 20
	results := make(chan error, callers)
	tokens := make([]uuid.UUID, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		tokens[i] = uuid.New()
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- s.Claim(ctx, iv.ID, "p1", "note", epoch, tokens[i])
		}()
	}
	wg.Wait()
	close(results)
	wins, losses := 0, 0
	for err := range results {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, gate.ErrNotPending):
			losses++
		default:
			t.Errorf("Claim: unexpected error %v", err)
		}
	}
	if wins != 1 || losses != callers-1 {
		t.Errorf("claims: %d won, %d lost; want 1 and %d", wins, losses, callers-1)
	}
	got, _ := s.Get(ctx, iv.ID)
	if got.Status != gate.StatusPending || got.DecidedBy != "p1" || got.DecisionNote != "note" || got.DecidedAt == nil || !got.DecidedAt.Equal(epoch) {
		t.Errorf("claimed row = %+v; want pending, decided by p1 with its note and time", got)
	}
	if !slices.Contains(tokens, got.ClaimToken) {
		t.Errorf("claim token = %v; want the winner's, one of the callers'", got.ClaimToken)
	}
	if err := s.Claim(ctx, uuid.New(), "p1", "", epoch, uuid.New()); !errors.Is(err, gate.ErrNotFound) {
		t.Errorf("Claim unknown = %v, want ErrNotFound", err)
	}
}

func contractComplete(t *testing.T, s gate.Store) {
	ctx := context.Background()
	iv := row("a1", "k1", "w1", 0)
	mustCreate(t, s, iv)
	if _, err := s.Complete(ctx, iv.ID, gate.Completion{Status: gate.StatusExecuted}); !errors.Is(err, gate.ErrNotPending) {
		t.Errorf("Complete before Claim = %v, want ErrNotPending", err)
	}
	if err := s.Claim(ctx, iv.ID, "p1", "", epoch, uuid.New()); err != nil {
		t.Fatal(err)
	}
	end := epoch.Add(time.Minute)
	done, err := s.Complete(ctx, iv.ID, gate.Completion{Status: gate.StatusExecuted, Outcome: "ok", At: end, Args: map[string]any{"n": 2}})
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != gate.StatusExecuted || done.Outcome != "ok" || done.ExecutedAt == nil || !done.ExecutedAt.Equal(end) || done.Args["n"] != 2.0 {
		t.Errorf("executed row = %+v", done)
	}
	if _, err := s.Complete(ctx, iv.ID, gate.Completion{Status: gate.StatusFailed}); !errors.Is(err, gate.ErrNotPending) {
		t.Errorf("second Complete = %v, want ErrNotPending", err)
	}
	other := row("a1", "k2", "w2", 0)
	mustCreate(t, s, other)
	_ = s.Claim(ctx, other.ID, "p1", "", epoch, uuid.New())
	refused, err := s.Complete(ctx, other.ID, gate.Completion{Status: gate.StatusRefused, Outcome: "no", At: end, Args: map[string]any{"n": 3}})
	if err != nil || refused.ExecutedAt != nil || refused.Status != gate.StatusRefused || refused.Outcome != "no" || refused.Args["n"] != 1.0 {
		t.Errorf("refused row = %+v, %v; want no ExecutedAt and the proposal's Args", refused, err)
	}
}

func contractExpireDue(t *testing.T, s gate.Store) {
	ctx := context.Background()
	unclaimed := row("a1", "k1", "w1", 0)
	claimed := row("a1", "k2", "w2", 0)
	fresh := row("a1", "k3", "w3", 0)
	freshClaim := row("a1", "k4", "w4", 0)
	fresh.ExpiresAt = epoch.Add(time.Hour)
	for _, iv := range []gate.Intervention{unclaimed, claimed, fresh, freshClaim} {
		mustCreate(t, s, iv)
	}
	_ = s.Claim(ctx, claimed.ID, "p1", "", epoch, uuid.New())
	_ = s.Claim(ctx, freshClaim.ID, "p1", "", epoch.Add(11*time.Minute), uuid.New())

	if err := s.ExpireDue(ctx, epoch.Add(14*time.Minute)); err != nil {
		t.Fatal(err)
	}
	want := func(iv gate.Intervention, status gate.Status, outcome string) {
		t.Helper()
		got, err := s.Get(ctx, iv.ID)
		if err != nil || got.Status != status || got.Outcome != outcome {
			t.Errorf("row %s = %q %q (%v); want %q %q", iv.Subject.ID, got.Status, got.Outcome, err, status, outcome)
		}
	}
	want(unclaimed, gate.StatusPending, "")
	want(claimed, gate.StatusFailed, gate.InterruptedOutcome)
	want(freshClaim, gate.StatusPending, "")

	if err := s.ExpireDue(ctx, epoch.Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	want(unclaimed, gate.StatusExpired, "")
	want(fresh, gate.StatusPending, "")
	want(freshClaim, gate.StatusPending, "")
	if _, found, _ := s.PendingFor(ctx, unclaimed.Subject); found {
		t.Error("an expired row still holds its subject")
	}
}

// contractClaimAfterGrace pins what the gate's late-claim check relies on: once ExpireDue has failed
// a claimed row, Get shows it failed with the claim's token and neither Complete nor a new Claim
// changes it.
func contractClaimAfterGrace(t *testing.T, s gate.Store) {
	ctx := context.Background()
	iv := row("a1", "k1", "w1", 0)
	mustCreate(t, s, iv)
	token := uuid.New()
	if err := s.Claim(ctx, iv.ID, "p1", "", epoch, token); err != nil {
		t.Fatal(err)
	}
	if err := s.ExpireDue(ctx, epoch.Add(gate.ApprovalGrace)); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, iv.ID)
	if err != nil || got.Status != gate.StatusFailed || got.ClaimToken != token || got.Outcome != gate.InterruptedOutcome {
		t.Fatalf("row = %q %q (%v); want failed as interrupted, still carrying the token", got.Status, got.Outcome, err)
	}
	done := gate.Completion{Status: gate.StatusExecuted, Outcome: "ok", At: epoch.Add(gate.ApprovalGrace)}
	if _, err := s.Complete(ctx, iv.ID, done); !errors.Is(err, gate.ErrNotPending) {
		t.Errorf("Complete of a failed row = %v, want ErrNotPending", err)
	}
	if err := s.Claim(ctx, iv.ID, "p2", "", epoch, uuid.New()); !errors.Is(err, gate.ErrNotPending) {
		t.Errorf("Claim of a failed row = %v, want ErrNotPending", err)
	}
}

func contractListFilters(t *testing.T, s gate.Store) {
	ctx := context.Background()
	a := row("a1", "k1", "w1", 0)
	b := row("a2", "k2", "w2", 10)
	b.Kind = "pause"
	c := row("a1", "k3", "w3", 20)
	c.Status = gate.StatusDenied
	for _, iv := range []gate.Intervention{a, b, c} {
		mustCreate(t, s, iv)
	}
	w1 := a.Subject
	cases := []struct {
		name string
		f    gate.Filter
		want []uuid.UUID
	}{
		{"all, newest first", gate.Filter{}, []uuid.UUID{c.ID, b.ID, a.ID}},
		{"status", gate.Filter{Status: gate.StatusDenied}, []uuid.UUID{c.ID}},
		{"kind", gate.Filter{Kind: "pause"}, []uuid.UUID{b.ID}},
		{"subject", gate.Filter{Subject: &w1}, []uuid.UUID{a.ID}},
		{"proposer", gate.Filter{ProposedBy: "a1"}, []uuid.UUID{c.ID, a.ID}},
		{"since keeps the boundary", gate.Filter{Since: b.CreatedAt}, []uuid.UUID{c.ID, b.ID}},
		{"until leaves out the boundary", gate.Filter{Until: b.CreatedAt}, []uuid.UUID{a.ID}},
		{"since and until make a half-open window", gate.Filter{Since: a.CreatedAt, Until: c.CreatedAt}, []uuid.UUID{b.ID, a.ID}},
		{"since is cut to the microsecond like the database", gate.Filter{Since: b.CreatedAt.Add(500 * time.Nanosecond)}, []uuid.UUID{c.ID, b.ID}},
		{"until is cut to the microsecond like the database", gate.Filter{Until: b.CreatedAt.Add(500 * time.Nanosecond)}, []uuid.UUID{a.ID}},
		{"combined", gate.Filter{ProposedBy: "a1", Kind: "reset", Since: c.CreatedAt}, []uuid.UUID{c.ID}},
		{"none", gate.Filter{Kind: "unknown"}, []uuid.UUID{}},
	}
	for _, tc := range cases {
		got, err := s.List(ctx, tc.f)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		ids := make([]uuid.UUID, len(got))
		for i, iv := range got {
			ids[i] = iv.ID
		}
		if len(ids) != len(tc.want) {
			t.Errorf("%s: got %d rows, want %d", tc.name, len(ids), len(tc.want))
			continue
		}
		for i := range ids {
			if ids[i] != tc.want[i] {
				t.Errorf("%s: row %d is %v, want %v", tc.name, i, ids[i], tc.want[i])
			}
		}
	}
}

func contractListLimit(t *testing.T, s gate.Store) {
	ctx := context.Background()
	for i := 0; i < gate.MaxList+5; i++ {
		iv := row("a1", uuid.NewString(), uuid.NewString(), i)
		iv.Status = gate.StatusDenied
		mustCreate(t, s, iv)
	}
	for _, tc := range []struct{ limit, want int }{{3, 3}, {1, 1}, {0, gate.MaxList}, {-1, gate.MaxList}, {gate.MaxList + 1, gate.MaxList}} {
		got, err := s.List(ctx, gate.Filter{Limit: tc.limit})
		if err != nil || len(got) != tc.want {
			t.Errorf("List(limit %d) = %d rows, %v; want %d", tc.limit, len(got), err, tc.want)
		}
	}
	got, _ := s.List(ctx, gate.Filter{Limit: 2})
	if !got[0].CreatedAt.After(got[1].CreatedAt) || !got[0].CreatedAt.Equal(epoch.Add(time.Duration(gate.MaxList+4)*time.Minute)) {
		t.Errorf("limited list does not start with the newest row: %v, %v", got[0].CreatedAt, got[1].CreatedAt)
	}
}

func contractCopies(t *testing.T, s gate.Store) {
	ctx := context.Background()
	iv := row("a1", "k1", "w1", 0)
	iv.Args = map[string]any{"list": []any{"x"}, "n": 1}
	mustCreate(t, s, iv)
	got, _ := s.Get(ctx, iv.ID)
	got.Evidence[0] = "changed"
	got.Expect["state"] = "changed"
	got.Args["n"] = 99
	got.Args["list"].([]any)[0] = "changed"
	delete(got.Args, "list")
	again, _ := s.Get(ctx, iv.ID)
	if again.Evidence[0] != "e" || again.Expect["state"] != "on" || again.Args["n"] != 1.0 || again.Args["list"].([]any)[0] != "x" {
		t.Errorf("a returned row shares memory with the store: %+v", again)
	}
	iv.Evidence[0], iv.Expect["state"] = "changed", "changed"
	again, _ = s.Get(ctx, iv.ID)
	if again.Evidence[0] != "e" || again.Expect["state"] != "on" {
		t.Errorf("the store shares memory with the row passed to Create: %+v", again)
	}
}

func contractClaimNeedsDecider(t *testing.T, s gate.Store) {
	ctx := context.Background()
	iv := row("a1", "k1", "w1", 0)
	mustCreate(t, s, iv)
	if err := s.Claim(ctx, iv.ID, "", "n", epoch, uuid.New()); !errors.Is(err, gate.ErrInvalid) {
		t.Errorf("Claim with empty by = %v, want ErrInvalid", err)
	}
	got, _ := s.Get(ctx, iv.ID)
	if got.DecidedBy != "" || got.DecidedAt != nil {
		t.Errorf("row after rejected claim = %+v, want unclaimed", got)
	}
}

func contractClaimExpiry(t *testing.T, s gate.Store) {
	ctx := context.Background()
	iv := row("a1", "k1", "w1", 0)
	mustCreate(t, s, iv)
	if err := s.Claim(ctx, iv.ID, "p1", "", iv.ExpiresAt, uuid.New()); !errors.Is(err, gate.ErrExpired) {
		t.Errorf("Claim at ExpiresAt = %v, want ErrExpired", err)
	}
	if err := s.Claim(ctx, iv.ID, "p1", "", iv.ExpiresAt.Add(time.Second), uuid.New()); !errors.Is(err, gate.ErrExpired) {
		t.Errorf("Claim after ExpiresAt = %v, want ErrExpired", err)
	}
	got, _ := s.Get(ctx, iv.ID)
	if got.DecidedBy != "" {
		t.Errorf("row decided by %q after expired claims, want unclaimed", got.DecidedBy)
	}
	if err := s.Claim(ctx, iv.ID, "p1", "", iv.ExpiresAt.Add(-time.Nanosecond), uuid.New()); err != nil {
		t.Errorf("Claim just before ExpiresAt = %v, want nil", err)
	}
}

func contractRoundTrip(t *testing.T, s gate.Store) {
	ctx := context.Background()
	iv := row("a1", "k1", "w1", 0)
	iv.Args = map[string]any{"n": 3, "nested": map[string]any{"list": []any{"x", 2}}}
	iv.CreatedAt = epoch.Add(234 * time.Nanosecond)
	iv.Evidence = nil
	plain := row("a1", "k2", "w2", 1)
	plain.Args = nil
	mustCreate(t, s, iv)
	mustCreate(t, s, plain)
	got, err := s.Get(ctx, iv.ID)
	if err != nil {
		t.Fatal(err)
	}
	nested, _ := got.Args["nested"].(map[string]any)
	list, _ := nested["list"].([]any)
	if got.Args["n"] != 3.0 || len(list) != 2 || list[0] != "x" || list[1] != 2.0 {
		t.Errorf("Args = %#v; want n=3.0 and nested.list=[x 2.0]", got.Args)
	}
	if !got.CreatedAt.Equal(epoch) || got.CreatedAt.Location() != time.UTC {
		t.Errorf("CreatedAt = %v; want %v in UTC, cut to the microsecond", got.CreatedAt, epoch)
	}
	if got.Evidence == nil || len(got.Evidence) != 0 {
		t.Errorf("Evidence = %#v; want empty and non-nil", got.Evidence)
	}
	got, _ = s.Get(ctx, plain.ID)
	if got.Args != nil {
		t.Errorf("Args = %#v; want nil", got.Args)
	}
}

func contractRequestHash(t *testing.T, s gate.Store) {
	ctx := context.Background()
	iv := row("a1", "k1", "w1", 0)
	iv.RequestHash = "abc123"
	mustCreate(t, s, iv)
	if got, _ := s.Get(ctx, iv.ID); got.RequestHash != "abc123" {
		t.Errorf("Get RequestHash = %q; want abc123", got.RequestHash)
	}
	if got, _, _ := s.ByKey(ctx, "a1", "k1"); got.RequestHash != "abc123" {
		t.Errorf("ByKey RequestHash = %q; want abc123", got.RequestHash)
	}
}

func contractReject(t *testing.T, s gate.Store) {
	ctx := context.Background()
	iv := row("a1", "k1", "w1", 0)
	mustCreate(t, s, iv)
	at := epoch.Add(time.Minute)
	got, err := s.Reject(ctx, iv.ID, "p1", "no", at)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != gate.StatusRejected || got.DecidedBy != "p1" || got.DecisionNote != "no" || got.DecidedAt == nil || !got.DecidedAt.Equal(at) || got.ExecutedAt != nil {
		t.Errorf("rejected row = %+v", got)
	}
	if _, err := s.Reject(ctx, iv.ID, "p2", "again", at); !errors.Is(err, gate.ErrNotPending) {
		t.Errorf("second Reject = %v, want ErrNotPending", err)
	}
	if _, err := s.Reject(ctx, uuid.New(), "p1", "", at); !errors.Is(err, gate.ErrNotFound) {
		t.Errorf("Reject unknown = %v, want ErrNotFound", err)
	}
	claimed := row("a1", "k2", "w2", 0)
	mustCreate(t, s, claimed)
	_ = s.Claim(ctx, claimed.ID, "p1", "", epoch, uuid.New())
	if _, err := s.Reject(ctx, claimed.ID, "p2", "x", at); !errors.Is(err, gate.ErrNotPending) {
		t.Errorf("Reject of a claimed row = %v, want ErrNotPending", err)
	}
	late := row("a1", "k3", "w3", 0)
	mustCreate(t, s, late)
	if _, err := s.Reject(ctx, late.ID, "p1", "x", late.ExpiresAt); !errors.Is(err, gate.ErrExpired) {
		t.Errorf("Reject at expiry = %v, want ErrExpired", err)
	}
}

func contractRejectRacesClaim(t *testing.T, s gate.Store) {
	ctx := context.Background()
	for i := 0; i < 20; i++ {
		iv := row("a1", fmt.Sprintf("k%d", i), fmt.Sprintf("w%d", i), 0)
		mustCreate(t, s, iv)
		var claimErr, rejectErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); claimErr = s.Claim(ctx, iv.ID, "p1", "", epoch, uuid.New()) }()
		go func() { defer wg.Done(); _, rejectErr = s.Reject(ctx, iv.ID, "p2", "no", epoch) }()
		wg.Wait()
		if (claimErr == nil) == (rejectErr == nil) {
			t.Fatalf("round %d: claim %v, reject %v; want exactly one to win", i, claimErr, rejectErr)
		}
		got, _ := s.Get(ctx, iv.ID)
		if rejectErr == nil && got.Status != gate.StatusRejected || claimErr == nil && got.DecidedBy != "p1" {
			t.Errorf("round %d: row = %+v does not match the winner", i, got)
		}
	}
}

func checkPage(t *testing.T, s gate.Store, f gate.Filter, want ...uuid.UUID) {
	t.Helper()
	rows, err := s.List(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	if !slices.Equal(ids, want) {
		t.Errorf("List before %v = %v, want %v", f.Before, ids, want)
	}
}

func contractListBefore(t *testing.T, s gate.Store) {
	var ids []uuid.UUID
	for _, offset := range []int{2, 1, 1, 1, 0} {
		iv := row("a1", uuid.NewString(), uuid.NewString(), offset)
		mustCreate(t, s, iv)
		ids = append(ids, iv.ID)
	}
	f := gate.Filter{Limit: 2}
	checkPage(t, s, f, ids[0], ids[3])
	f.Before = &ids[3]
	checkPage(t, s, f, ids[2], ids[1])
	f.Before = &ids[1]
	checkPage(t, s, f, ids[4])
	f.Before = &ids[4]
	checkPage(t, s, f)
}

func contractBeforeFilters(t *testing.T, s gate.Store) {
	add := func(offset int, status gate.Status, kind gate.Kind, subjectKind, id, by string) uuid.UUID {
		iv := row(by, uuid.NewString(), id, offset)
		iv.Status, iv.Kind, iv.Subject.Kind = status, kind, subjectKind
		mustCreate(t, s, iv)
		return iv.ID
	}
	const denied = gate.StatusDenied
	anchor := add(9, denied, "pause", "widget", "w1", "a1")
	add(8, denied, "reset", "widget", "w1", "a1")
	add(7, gate.StatusPending, "reset", "widget", "w1", "a1")
	add(6, denied, "pause", "widget", "w1", "a1")
	first := add(5, denied, "reset", "widget", "w1", "a1")
	add(4, denied, "reset", "other", "w1", "a1")
	add(3, denied, "reset", "widget", "w2", "a1")
	add(2, denied, "reset", "widget", "w1", "a2")
	second := add(1, denied, "reset", "widget", "w1", "a1")
	add(0, denied, "reset", "widget", "w1", "a1")
	f := gate.Filter{
		Before: &anchor, Status: denied, Kind: "reset", ProposedBy: "a1",
		Subject: &gate.Subject{Kind: "widget", ID: "w1"},
		Since:   epoch.Add(time.Minute), Until: epoch.Add(8 * time.Minute), Limit: 2,
	}
	checkPage(t, s, f, first, second)
	f.Before = &second
	checkPage(t, s, f)
}

func contractUnknownBefore(t *testing.T, s gate.Store) {
	for _, id := range []uuid.UUID{uuid.New(), uuid.Nil} {
		if _, err := s.List(context.Background(), gate.Filter{Before: &id}); !errors.Is(err, gate.ErrUnknownBefore) {
			t.Errorf("List before %v: got %v, want ErrUnknownBefore", id, err)
		}
	}
}
