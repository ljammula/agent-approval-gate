package walkrecord

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func unitWith(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "unit.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func keysOf(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := topLevelKeys(raw)
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

var sample = Traces{
	Without: Trace{Source: "recorded", Steps: []Step{{N: 1, Actor: "code", Name: "a"}}, Outcome: "o"},
	With:    Trace{Source: "recorded", Steps: []Step{{N: 1, Actor: "code", Name: "b"}}, Outcome: "o"},
}

func TestWriteAddsTracesAfterEvalWhenTheUnitHasNone(t *testing.T) {
	path := unitWith(t, `{"id":"u","eval":{"ref":"r"},"checks":[]}`)
	if err := write(path, sample); err != nil {
		t.Fatal(err)
	}
	if got, want := keysOf(t, path), []string{"id", "eval", "traces", "checks"}; !slices.Equal(got, want) {
		t.Errorf("keys = %v, want %v", got, want)
	}
}

func TestWriteAddsTracesLastWhenTheUnitHasNoEval(t *testing.T) {
	path := unitWith(t, `{"id":"u","checks":[]}`)
	if err := write(path, sample); err != nil {
		t.Fatal(err)
	}
	if got, want := keysOf(t, path), []string{"id", "checks", "traces"}; !slices.Equal(got, want) {
		t.Errorf("keys = %v, want %v", got, want)
	}
	var unit struct{ Traces Traces }
	raw, _ := os.ReadFile(path)
	if err := json.Unmarshal(raw, &unit); err != nil || unit.Traces.With.Steps[0].Name != "b" {
		t.Errorf("traces not written: %v %+v", err, unit.Traces)
	}
}

func TestWriteReplacesExistingTracesInPlace(t *testing.T) {
	path := unitWith(t, `{"id":"u","traces":{},"checks":[]}`)
	if err := write(path, sample); err != nil {
		t.Fatal(err)
	}
	if got, want := keysOf(t, path), []string{"id", "traces", "checks"}; !slices.Equal(got, want) {
		t.Errorf("keys = %v, want %v", got, want)
	}
}
