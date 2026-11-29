package main

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runCheck(t *testing.T, root string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(root, true, &out, &errb)
	return code, errb.String()
}

func copyTree(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestCheckFailures(t *testing.T) {
	cases := []struct{ dir, want string }{
		{"bad_schema", "unknown field"},
		{"bad_schema_missing", `missing required field "cost"`},
		{"bad_requires", `requires unknown unit "ghost"`},
		{"bad_cycle", "prerequisite cycle"},
		{"bad_mark", "found 0 times in flow"},
		{"bad_missing_file", "does not exist"},
		{"bad_full", "fully written unit needs a pitch with a rubric"},
		{"stale", "docs/patterns.md: generated file is stale"},
		{"bad_id_mismatch", `docs/learn/units/beta.json: id "gamma" must equal the file name "beta"`},
		{"bad_id_chars", `docs/learn/units/Bad-Id.json: id "Bad-Id" must match ^[a-z][a-z0-9_]*$`},
		{"bad_id_duplicate", `docs/learn/units/gamma.json: id "alpha" must equal the file name "gamma"`},
		{"bad_id_duplicate", `docs/learn/units/gamma.json: duplicate id "alpha", also in docs/learn/units/alpha.json`},
		{"bad_null_array", "docs/learn/units/alpha.json: aliases, checks[0].options must be an array, not null"},
		{"bad_oos_common", "docs/learn/units/alpha.json: flow needs at least one line"},
		{"bad_oos_common", "docs/learn/units/alpha.json: checks[0]: option 0 needs text and why"},
		{"bad_path_twice", `docs/learn/paths.json: unit "beta" is listed in more than one path ("p", "q")`},
		{"bad_path_dup_id", `docs/learn/paths.json: duplicate path id "p"`},
		{"bad_illustrative_built", "traces.with must be recorded (make walk-record), not illustrative"},
		{"bad_step_n", "traces.with step 1 has n=2, want 1"},
		{"bad_mark_substring", `traces.with step 1: mark "1 x" found 0 times in flow, want exactly once`},
		{"bad_result_better", `evals/results/patterns.json: "beta": better "up" must be higher or lower`},
		{"bad_result_unknown", `evals/results/patterns.json: "ghost" is not a known unit`},
		{"bad_result_not_implemented", `evals/results/patterns.json: "alpha" is measured but not implemented`},
		{"bad_result_n", `evals/results/patterns.json: "beta": n must be greater than 0`},
		{"bad_result_missing_number", `evals/results/patterns.json: "beta": missing required field "with"`},
		{"bad_placeholder_missing", "docs/learn/src/page.html: placeholder {{JS}} appears 0 times, want exactly once"},
		{"bad_placeholder", "docs/learn/src/page.html: placeholder {{DATA}} appears 2 times, want exactly once"},
	}
	for _, c := range cases {
		t.Run(c.dir, func(t *testing.T) {
			code, msg := runCheck(t, filepath.Join("testdata", c.dir))
			if code != 1 {
				t.Fatalf("exit %d, want 1; output: %s", code, msg)
			}
			if !strings.Contains(msg, c.want) {
				t.Fatalf("output %q does not contain %q", msg, c.want)
			}
		})
	}
}

func TestBuildThenCheckPasses(t *testing.T) {
	root := copyTree(t, "testdata/good")
	if code := run(root, false, io.Discard, io.Discard); code != 0 {
		t.Fatalf("build exit %d", code)
	}
	if code, msg := runCheck(t, root); code != 0 {
		t.Fatalf("check exit %d: %s", code, msg)
	}
}

func TestStaleLessonWithoutUnit(t *testing.T) {
	root := copyTree(t, "testdata/good")
	run(root, false, io.Discard, io.Discard)
	if err := os.WriteFile(filepath.Join(root, "docs/patterns/orphan.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, msg := runCheck(t, root); !strings.Contains(msg, "orphan.md") {
		t.Fatalf("orphan lesson not reported: %s", msg)
	}
}

func TestDeriveState(t *testing.T) {
	c, probs := Load("testdata/good")
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	st := map[string]State{}
	for _, u := range c.Units {
		st[u.ID] = DeriveState(c.Root, u, nil).State
	}
	if st["alpha"] != StateConcept || st["beta"] != StateImplemented {
		t.Fatalf("states = %v", st)
	}
	m := map[string]Measurement{"alpha": pairMeasurement("loss", 6, 9), "beta": pairMeasurement("loss", 6, 9)}
	if got := DeriveState(c.Root, c.ByID["alpha"], m); got.State != StateConcept || got.Result != nil {
		t.Fatalf("a result must not measure a unit that is not implemented: %+v", got)
	}
	if got := DeriveState(c.Root, c.ByID["beta"], m); got.State != StateImplemented {
		t.Fatalf("a result whose source files are absent must not measure a unit: %+v", got)
	}
	root := copyTree(t, "testdata/good")
	writePair(t, root, "beta", 6, 9)
	c2, _ := Load(root)
	if got := DeriveState(c2.Root, c2.ByID["beta"], m); got.State != StateMeasured || !got.Loss {
		t.Fatalf("measured loss not derived: %+v", got)
	}
	m["beta"] = pairMeasurement("tie", 6, 9) // fewer passes with, but the verdict says tie: not a loss
	if got := DeriveState(c2.Root, c2.ByID["beta"], m); got.State != StateMeasured || got.Loss {
		t.Fatalf("Loss must follow the verdict alone: %+v", got)
	}
}

func TestRenderDeterministic(t *testing.T) {
	c, _ := Load("testdata/good")
	a, err := Render(c)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Render(c)
	if len(a) != len(b) {
		t.Fatal("file sets differ")
	}
	for k := range a {
		if !bytes.Equal(a[k], b[k]) {
			t.Fatalf("%s differs between runs", k)
		}
	}
}

func TestRenderMarksStateAndEscapes(t *testing.T) {
	c, _ := Load("testdata/good")
	files, _ := Render(c)
	if !strings.HasPrefix(string(files["docs/learn/index.html"]), "<!-- Generated by") {
		t.Fatal("html lacks the generated header")
	}
	if !strings.Contains(string(files["docs/patterns/beta.md"]), "State: **implemented**") {
		t.Fatal("lesson lacks derived state")
	}
	if !strings.Contains(string(files["docs/patterns.md"]), "(phase 2)") {
		t.Fatal("missing file should render as plain text with its phase")
	}
}

func TestNilArraysRenderAsEmpty(t *testing.T) {
	u := Unit{Pitch: &Pitch{}, Traces: &Traces{}, Checks: []Check{{}}}
	u.fillEmptyArrays()
	b, err := json.Marshal(u)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"aliases":[]`, `"requires":[]`, `"flow":[]`, `"confused_with":[]`, `"checks":[{"question":"","options":[]}]`, `"rubric":[]`, `"steps":[]`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s lacks %s", b, want)
		}
	}
	if strings.Contains(string(b), "null") && !strings.Contains(string(b), `"scenario":null`) {
		t.Errorf("unexpected null in %s", b)
	}
}

func TestPlaceholdersFillInOnePass(t *testing.T) {
	root := copyTree(t, "testdata/good")
	src := filepath.Join(root, "docs/learn/src/page.js")
	if err := os.WriteFile(src, []byte("var x = '{{DATA}}';"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, _ := Load(root)
	files, err := Render(c)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(files["docs/learn/index.html"]), "{{DATA}}"); got != 1 {
		t.Fatalf("{{DATA}} appears %d times in the page, want the one the source text carries", got)
	}
}
