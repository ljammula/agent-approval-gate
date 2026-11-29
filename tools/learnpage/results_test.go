package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	withFile    = "evals/results/2026-11-30-support-triage.json"
	withoutFile = "evals/results/2026-11-30-support-triage-without-beta.json"
)

func f64(v float64) *float64 { return &v }

// pairMeasurement is the entry tools/evalsreport writes for a pair of n=10 runs of case c1.
func pairMeasurement(verdict string, with, without float64) Measurement {
	return Measurement{
		Metric: "decision passes", With: with, Without: without, Better: "higher", N: 10, Verdict: verdict, DecidedBy: "passes",
		CostWith: f64(0.1), CostWithout: nil, P95WithMs: 1200, P95WithoutMs: 900, Cases: []string{"c1"},
		Sources: ResultFiles{With: withFile, Without: withoutFile},
	}
}

// resultDoc is a live.v2 file with 10 runs of c1, `passes` of them passing on the decision (and failing
// the strict pass, so a reader that took the wrong field would count differently), and one run of c2.
func resultDoc(without *string, passes int) map[string]any {
	runs := []map[string]any{{"case": "c2", "passed": true, "decision_passed": true}}
	for i := 0; i < 10; i++ {
		runs = append(runs, map[string]any{"case": "c1", "passed": false, "decision_passed": i < passes})
	}
	return map[string]any{"meta": map[string]any{"without": without, "schema": "live.v2"}, "runs": runs}
}

func writeJSON(t *testing.T, root, rel string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// writePair writes both result files for unit id, with `with` and `without` decision passes of c1.
func writePair(t *testing.T, root, id string, with, without int) {
	t.Helper()
	writeJSON(t, root, withFile, resultDoc(nil, with))
	writeJSON(t, root, withoutFile, resultDoc(&id, without))
}

func writeEntry(t *testing.T, root string, m Measurement) {
	t.Helper()
	writeJSON(t, root, "evals/results/patterns.json", map[string]Measurement{"beta": m})
}

func TestAMeasuredPairPassesTheCheckAndRendersVerdictAndLinks(t *testing.T) {
	root := copyTree(t, "testdata/good")
	writePair(t, root, "beta", 9, 6)
	writeEntry(t, root, pairMeasurement("win", 9, 6))
	if code := run(root, false, os.Stdout, os.Stderr); code != 0 {
		t.Fatalf("build exit %d", code)
	}
	if code, msg := runCheck(t, root); code != 0 {
		t.Fatalf("check exit %d: %s", code, msg)
	}
	lesson, err := os.ReadFile(filepath.Join(root, "docs/patterns/beta.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"State: **measured**", "with 9, without 6", "a win", "Cost per task: with $0.1000, without n/a", "[with](../../" + withFile + ")", "[without](../../" + withoutFile + ")"} {
		if !strings.Contains(string(lesson), want) {
			t.Errorf("lesson lacks %q:\n%s", want, lesson)
		}
	}
}

func TestResultEntryChecks(t *testing.T) {
	good := "beta"
	other := "alpha"
	cases := []struct {
		name  string
		setup func(t *testing.T, root string) Measurement
		want  string
	}{
		{"source_missing", func(t *testing.T, root string) Measurement {
			writeJSON(t, root, withFile, resultDoc(nil, 9))
			return pairMeasurement("win", 9, 6)
		}, `sources.without "` + withoutFile + `" is not a file in the repo`},
		{"source_outside_repo", func(t *testing.T, root string) Measurement {
			m := pairMeasurement("win", 9, 6)
			m.Sources.With = "../outside.json"
			writeJSON(t, root, withoutFile, resultDoc(&good, 6))
			return m
		}, `sources.with "../outside.json" is not a file in the repo`},
		{"without_names_another_unit", func(t *testing.T, root string) Measurement {
			writeJSON(t, root, withFile, resultDoc(nil, 9))
			writeJSON(t, root, withoutFile, resultDoc(&other, 6))
			return pairMeasurement("win", 9, 6)
		}, `sources.without must have meta.without "beta"`},
		{"with_is_a_without_arm", func(t *testing.T, root string) Measurement {
			writeJSON(t, root, withFile, resultDoc(&good, 9))
			writeJSON(t, root, withoutFile, resultDoc(&good, 6))
			return pairMeasurement("win", 9, 6)
		}, "sources.with is a without arm"},
		{"with_count_differs", func(t *testing.T, root string) Measurement {
			writePair(t, root, "beta", 9, 6)
			return pairMeasurement("win", 10, 6)
		}, "the sources pass 9 with and 6 without, the entry says 10 and 6"},
		{"without_count_differs", func(t *testing.T, root string) Measurement {
			writePair(t, root, "beta", 9, 6)
			return pairMeasurement("win", 9, 5)
		}, "the sources pass 9 with and 6 without, the entry says 9 and 5"},
		{"n_differs", func(t *testing.T, root string) Measurement {
			writePair(t, root, "beta", 9, 6)
			m := pairMeasurement("win", 9, 6)
			m.N = 5
			return m
		}, "n is 5 but the sources hold 10 runs with and 10 without of its cases"},
		{"bad_verdict", func(t *testing.T, root string) Measurement {
			writePair(t, root, "beta", 9, 6)
			return pairMeasurement("victory", 9, 6)
		}, `verdict "victory" must be win, loss or tie`},
		{"bad_decided_by", func(t *testing.T, root string) Measurement {
			writePair(t, root, "beta", 9, 6)
			m := pairMeasurement("win", 9, 6)
			m.DecidedBy = "luck"
			return m
		}, `decided_by "luck" must be passes, cost, none or opposed`},
		{"no_cases", func(t *testing.T, root string) Measurement {
			writePair(t, root, "beta", 9, 6)
			m := pairMeasurement("win", 9, 6)
			m.Cases = nil
			return m
		}, "cases must name at least one case"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := copyTree(t, "testdata/good")
			writeEntry(t, root, c.setup(t, root))
			code, msg := runCheck(t, root)
			if code != 1 || !strings.Contains(msg, c.want) {
				t.Fatalf("exit %d, output %q does not contain %q", code, msg, c.want)
			}
		})
	}
}

// A variant's pair is keyed "<unit>@<variant>", beside the plain pair, and its files carry meta.variant.
func TestAVariantEntryIsCheckedBesideThePlainOne(t *testing.T) {
	const tiersWith, tiersWithout = "evals/results/2026-11-30-support-triage-tiers.json", "evals/results/2026-11-30-support-triage-tiers-without-beta.json"
	variantDoc := func(without *string, passes int, variant string) map[string]any {
		doc := resultDoc(without, passes)
		doc["meta"].(map[string]any)["variant"] = variant
		return doc
	}
	beta := "beta"
	setup := func(t *testing.T, with, without string) string {
		root := copyTree(t, "testdata/good")
		writePair(t, root, "beta", 9, 6)
		writeJSON(t, root, tiersWith, variantDoc(nil, 8, with))
		writeJSON(t, root, tiersWithout, variantDoc(&beta, 3, without))
		tiers := pairMeasurement("win", 8, 3)
		tiers.Sources = ResultFiles{With: tiersWith, Without: tiersWithout}
		writeJSON(t, root, "evals/results/patterns.json", map[string]Measurement{
			"beta": pairMeasurement("win", 9, 6), "beta@tiers": tiers,
		})
		return root
	}
	good := setup(t, "tiers", "tiers")
	if code := run(good, false, os.Stdout, os.Stderr); code != 0 {
		t.Fatalf("build exit %d", code)
	}
	if code, msg := runCheck(t, good); code != 0 {
		t.Fatalf("check exit %d: %s", code, msg)
	}
	page, err := os.ReadFile(filepath.Join(good, "docs/patterns/beta.md"))
	if err != nil || !strings.Contains(string(page), "with 9, without 6") || strings.Contains(string(page), "with 8, without 3") {
		t.Fatalf("the unit page must show the plain pair only (%v):\n%s", err, page)
	}
	code, msg := runCheck(t, setup(t, "tiers", "other"))
	if code != 1 || !strings.Contains(msg, `sources.without has meta.variant "other", the entry's variant is "tiers"`) {
		t.Fatalf("exit %d: %s", code, msg)
	}
}

func TestAnOldShapedEntryIsRefused(t *testing.T) {
	root := copyTree(t, "testdata/good")
	old := `{"beta": {"metric": "m", "with": 1, "without": 0.5, "better": "higher", "n": 5}}`
	if err := os.MkdirAll(filepath.Join(root, "evals/results"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "evals/results/patterns.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	code, msg := runCheck(t, root)
	if code != 1 || !strings.Contains(msg, fmt.Sprintf("missing required field %q", "verdict")) {
		t.Fatalf("exit %d: %s", code, msg)
	}
}

func TestAnEntryWithoutTheReasonFieldsIsRefused(t *testing.T) {
	for _, field := range []string{"decided_by", "ceiling"} {
		t.Run(field, func(t *testing.T) {
			root := copyTree(t, "testdata/good")
			writePair(t, root, "beta", 9, 6)
			data, err := json.Marshal(pairMeasurement("win", 9, 6))
			if err != nil {
				t.Fatal(err)
			}
			var entry map[string]json.RawMessage
			if err := json.Unmarshal(data, &entry); err != nil {
				t.Fatal(err)
			}
			delete(entry, field)
			writeJSON(t, root, "evals/results/patterns.json", map[string]any{"beta": entry})
			code, msg := runCheck(t, root)
			if code != 1 || !strings.Contains(msg, fmt.Sprintf("missing required field %q", field)) {
				t.Fatalf("exit %d: %s", code, msg)
			}
		})
	}
}

func TestVerdictLabel(t *testing.T) {
	const note = "(both arms passed every run; the probes had no case where the pattern could help)"
	cases := []struct {
		verdict, decidedBy string
		ceiling            bool
		want               string
	}{
		{"win", "cost", false, "win: same decisions, lower cost"},
		{"loss", "passes", false, "loss: worse decisions"},
		{"loss", "cost", false, "loss: no gain, higher cost"},
		{"win", "passes", false, "win"},
		{"tie", "opposed", false, "tie"},
		{"tie", "none", true, "tie " + note},
		{"win", "cost", true, "win: same decisions, lower cost " + note},
	}
	for _, c := range cases {
		m := Measurement{Verdict: c.verdict, DecidedBy: c.decidedBy, Ceiling: c.ceiling}
		if got := m.VerdictLabel(); got != c.want {
			t.Errorf("%+v: label %q, want %q", c, got, c.want)
		}
	}
}

func TestTheLessonAndTheCatalogShowTheLabel(t *testing.T) {
	root := copyTree(t, "testdata/good")
	writePair(t, root, "beta", 9, 9)
	m := pairMeasurement("tie", 9, 9)
	m.DecidedBy, m.Ceiling = "none", true
	writeEntry(t, root, m)
	if code := run(root, false, os.Stdout, os.Stderr); code != 0 {
		t.Fatalf("build exit %d", code)
	}
	lesson, _ := os.ReadFile(filepath.Join(root, "docs/patterns/beta.md"))
	catalog, _ := os.ReadFile(filepath.Join(root, "docs/patterns.md"))
	for name, text := range map[string]string{"lesson": string(lesson), "catalog": string(catalog)} {
		if !strings.Contains(text, "both arms passed every run; the probes had no case where the pattern could help") {
			t.Errorf("%s lacks the ceiling note:\n%s", name, text)
		}
	}
	m = pairMeasurement("win", 9, 9)
	m.DecidedBy = "cost"
	writeEntry(t, root, m)
	if code := run(root, false, os.Stdout, os.Stderr); code != 0 {
		t.Fatalf("build exit %d", code)
	}
	lesson, _ = os.ReadFile(filepath.Join(root, "docs/patterns/beta.md"))
	if !strings.Contains(string(lesson), "a win: same decisions, lower cost") {
		t.Errorf("lesson lacks the cost label:\n%s", lesson)
	}
}
