package router

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

var now = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

func alert(kind, id string, priority int, opened time.Time) AlertRef {
	return AlertRef{Kind: kind, Subject: gate.Subject{Kind: "widget", ID: id}, Priority: priority, OpenedAt: opened}
}

func reg() Registry { return Registry{Owners: map[string][]string{"a1": {"stuck", "late"}}} }

// names lists the candidates as kind/subject-id.
func names(cs []Candidate) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Task.Kind+"/"+c.Task.Subject.ID)
	}
	return out
}

func TestPriorityClaimsHigherFirst(t *testing.T) {
	open := []AlertRef{alert("stuck", "low", 1, now), alert("stuck", "high", 7, now), alert("stuck", "mid", 4, now)}
	got := names(Candidates("a1", reg(), open, now))
	want := []string{"stuck/high", "stuck/mid", "stuck/low"}
	if !slices.Equal(got, want) {
		t.Errorf("ranking = %v, want %v", got, want)
	}
}

func TestAgingLiftsAnOldLowPriorityAlert(t *testing.T) {
	old := alert("late", "old", 0, now.Add(-90*time.Minute))
	open := []AlertRef{alert("stuck", "n1", 9, now), alert("stuck", "n2", 9, now), alert("stuck", "n3", 9, now), old}
	got := names(Candidates("a1", reg(), open, now))
	want := []string{"stuck/n1", "late/old", "stuck/n2", "stuck/n3"}
	if !slices.Equal(got, want) {
		t.Errorf("ranking = %v, want %v", got, want)
	}
	young := alert("late", "young", 0, now.Add(-89*time.Minute))
	got = names(Candidates("a1", reg(), []AlertRef{alert("stuck", "n1", 9, now), young}, now))
	if want := []string{"stuck/n1", "late/young"}; !slices.Equal(got, want) {
		t.Errorf("89 minutes old: ranking = %v, want %v (still at level 8)", got, want)
	}
}

func TestAgingStepsOneLevelPerTenMinutes(t *testing.T) {
	cases := []struct {
		age      time.Duration
		priority int
		want     int
	}{
		{0, 2, 2}, {9*time.Minute + 59*time.Second, 2, 2}, {10 * time.Minute, 2, 3}, {35 * time.Minute, 2, 5},
		{10 * time.Hour, 0, 9}, {-time.Hour, 4, 4},
	}
	for _, c := range cases {
		got := rankedAlerts([]AlertRef{alert("stuck", "x", c.priority, now.Add(-c.age))}, []string{"stuck"}, now)
		if len(got) != 1 || got[0].effective != c.want {
			t.Errorf("priority %d aged %s: %+v, want effective %d", c.priority, c.age, got, c.want)
		}
	}
}

func TestKindsTakeTurnsWithinOneLevel(t *testing.T) {
	var open []AlertRef
	for i := range 4 {
		open = append(open, alert("stuck", fmt.Sprint("s", i), 5, now))
	}
	open = append(open, alert("late", "l0", 5, now), alert("late", "l1", 5, now))
	got := names(Candidates("a1", reg(), open, now))
	want := []string{"stuck/s0", "late/l0", "stuck/s1", "late/l1", "stuck/s2", "stuck/s3"}
	if !slices.Equal(got, want) {
		t.Errorf("ranking = %v, want %v", got, want)
	}
}

func TestKindsTakeTurnsOnlyInsideALevel(t *testing.T) {
	open := []AlertRef{alert("stuck", "s0", 5, now), alert("stuck", "s1", 5, now), alert("late", "l0", 2, now)}
	got := names(Candidates("a1", reg(), open, now))
	want := []string{"stuck/s0", "stuck/s1", "late/l0"}
	if !slices.Equal(got, want) {
		t.Errorf("ranking = %v, want %v", got, want)
	}
}

func TestPriorityIsClamped(t *testing.T) {
	open := []AlertRef{alert("stuck", "neg", -5, now), alert("stuck", "big", 50, now)}
	cs := Candidates("a1", reg(), open, now)
	if got := names(cs); !slices.Equal(got, []string{"stuck/big", "stuck/neg"}) {
		t.Fatalf("ranking = %v", got)
	}
	if cs[0].Task.Priority != 9 || cs[1].Task.Priority != 0 {
		t.Errorf("priorities = %d, %d; want 9, 0", cs[0].Task.Priority, cs[1].Task.Priority)
	}
}

func TestOnlyOwnedKindsAreOffered(t *testing.T) {
	open := []AlertRef{alert("other", "x", 9, now), alert("stuck", "ok", 0, now), alert("stuck", "", 0, now)}
	if got := names(Candidates("a1", reg(), open, now)); !slices.Equal(got, []string{"stuck/ok"}) {
		t.Errorf("ranking = %v, want only stuck/ok", got)
	}
}

func TestScheduledPeriodsComeFirstWithTheirOwnDedupeWindow(t *testing.T) {
	r := Registry{Owners: map[string][]string{"a1": {"stuck", "brief"}}, Scheduled: map[string]time.Duration{"brief": 24 * time.Hour, "orphan": time.Hour}}
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	cs := Candidates("a1", r, []AlertRef{alert("stuck", "s0", 9, at)}, at)
	if got := names(cs); !slices.Equal(got, []string{"brief/2029-12-31T00:00:00Z", "stuck/s0"}) {
		t.Fatalf("ranking = %v", got)
	}
	if cs[0].DedupeWindow != 24*time.Hour || cs[1].DedupeWindow != DedupeWindow {
		t.Errorf("windows = %s, %s", cs[0].DedupeWindow, cs[1].DedupeWindow)
	}
	if cs[0].Task.Subject.Kind != "period" {
		t.Errorf("scheduled subject kind = %q, want period", cs[0].Task.Subject.Kind)
	}
	want := `{"kind":"brief","period_end":"2030-01-01T00:00:00Z","period_start":"2029-12-31T00:00:00Z"}`
	if string(cs[0].Task.Payload) != want {
		t.Errorf("payload = %s, want %s", cs[0].Task.Payload, want)
	}
}

func TestAnUnstorablePayloadBecomesNull(t *testing.T) {
	a := alert("stuck", "x", 0, now)
	a.Payload = []byte(`{"a":"\u0000"}`)
	b := alert("stuck", "y", 0, now)
	b.Payload = []byte(`{not json`)
	c := alert("stuck", "z", 0, now)
	c.Payload = []byte(`{"ok":1}`)
	cs := Candidates("a1", reg(), []AlertRef{a, b, c}, now)
	if string(cs[0].Task.Payload) != "null" || string(cs[1].Task.Payload) != "null" || string(cs[2].Task.Payload) != `{"ok":1}` {
		t.Errorf("payloads = %s %s %s", cs[0].Task.Payload, cs[1].Task.Payload, cs[2].Task.Payload)
	}
}

func TestAnAlertWithUnboundedIdentityIsNotACandidate(t *testing.T) {
	long := alert("stuck", strings.Repeat("x", 5000), 9, now)
	badSubjectKind := alert("stuck", "k", 9, now)
	badSubjectKind.Subject.Kind = "Widget"
	longKind := alert(strings.Repeat("a", gate.MaxKindLen+1), "lk", 9, now)
	upperKind := alert("Stuck", "uk", 9, now)
	invalidID := alert("stuck", "bad\xff", 9, now)
	good := alert("stuck", "good", 0, now)
	r := Registry{Owners: map[string][]string{"a1": {"stuck", "Stuck", longKind.Kind}}}
	got := names(Candidates("a1", r, []AlertRef{long, badSubjectKind, longKind, upperKind, invalidID, good}, now))
	if want := []string{"stuck/good"}; !slices.Equal(got, want) {
		t.Errorf("candidates = %v, want %v", got, want)
	}
}

func TestSafePayload(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"lone surrogate", `{"note":"\ud800"}`, "{\"note\":\"\ufffd\"}"},
		{"invalid utf-8", "{\"note\":\"a\xffb\"}", "{\"note\":\"a\ufffdb\"}"},
		{"nul", `{"a":"\u0000"}`, `null`},
		{"not json", `{not json`, `null`},
		{"ok", `{"ok": 1}`, `{"ok":1}`},
		{"over 64 KiB", `{"a":"` + strings.Repeat("x", 70*1024) + `"}`, `null`},
	}
	for _, c := range cases {
		if got := string(safePayload([]byte(c.in))); got != c.want {
			t.Errorf("%s: safePayload = %.60s, want %s", c.name, got, c.want)
		}
	}
}
