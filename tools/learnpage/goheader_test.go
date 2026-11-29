package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const goodHeader = `// Package x does a thing.
package x

// Pattern: a pattern. Sources: Somebody.
//
// Problem: a problem.
//
// Flow:
//
//	1. one   does a thing
//
// Switch: a switch.
//
// Scenario: a scenario.
//
// Cost: a cost.
//
// Not for: something.
//
// Eval: TestX.
//
// Walk: go test ./x -run TestX -v

import "fmt"
`

// goUnitTree is a corpus of one unit whose code is a Go file with the given source.
func goUnitTree(t *testing.T, builtPhase int, phase int, file, src string) *Corpus {
	t.Helper()
	root := copyTree(t, "testdata/good")
	paths := `{"built_phase": ` + strconv.Itoa(builtPhase) + `, "paths": [{"id": "p", "title": "P", "order": 1, "units": ["alpha", "beta"], "requires": []}]}`
	write(t, root, "docs/learn/paths.json", paths)
	beta, err := os.ReadFile(filepath.Join(root, "docs/learn/units/beta.json"))
	if err != nil {
		t.Fatal(err)
	}
	unit := strings.Replace(string(beta), `"file": "code/beta.py",
    "phase": 1`, `"file": "`+file+`",
    "phase": `+strconv.Itoa(phase), 1)
	write(t, root, "docs/learn/units/beta.json", unit)
	if src != "" {
		write(t, root, file, src)
	}
	c, probs := Load(root)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	return c
}

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGoHeaderOfABuiltUnitHasTheNineSectionsInSequence(t *testing.T) {
	c := goUnitTree(t, 16, 16, "code/x.go", goodHeader)
	if p := validateGoHeaders(c); len(p) != 0 {
		t.Errorf("a complete header: %v, want none", p)
	}
}

func TestGoHeaderProblems(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"a missing section", strings.Replace(goodHeader, "// Cost: a cost.\n//\n", "", 1), `missing the "Cost:" section`},
		{"sections out of order", strings.Replace(strings.Replace(goodHeader, "// Cost: a cost.\n//\n", "", 1), "// Walk:", "// Cost: a cost.\n//\n// Walk:", 1), "out of sequence"},
		{"no sources", strings.Replace(goodHeader, " Sources: Somebody.", "", 1), `"Sources:" before "Problem:"`},
		{"no header at all", "// Package x does a thing.\npackage x\n", `no header comment starting with "// Pattern:"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := goUnitTree(t, 16, 16, "code/x.go", tc.src)
			p := validateGoHeaders(c)
			if len(p) == 0 || !strings.Contains(strings.Join(p, "\n"), tc.want) {
				t.Errorf("problems = %v, want one containing %q", p, tc.want)
			}
		})
	}
}

func TestGoHeaderIsOnlyCheckedForBuiltGoUnitsFromPhaseTwelve(t *testing.T) {
	bare := "package x\n"
	cases := []struct {
		name              string
		built, phase      int
		file, src         string
		wantCheckedByFile bool
	}{
		{"phase before 12", 16, 11, "code/x.go", bare, false},
		{"not built yet", 12, 16, "code/x.go", bare, false},
		{"a python file", 16, 16, "code/x.py", bare, false},
		{"a file that does not exist", 16, 16, "code/x.go", "", false},
		{"built, phase 12", 16, 12, "code/x.go", bare, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := goUnitTree(t, tc.built, tc.phase, tc.file, tc.src)
			if got := len(validateGoHeaders(c)) > 0; got != tc.wantCheckedByFile {
				t.Errorf("header problems reported = %v, want %v", got, tc.wantCheckedByFile)
			}
		})
	}
}

func TestValidateReportsAGoHeaderProblem(t *testing.T) {
	c := goUnitTree(t, 16, 16, "code/x.go", "package x\n")
	if p := Validate(c); !strings.Contains(strings.Join(p, "\n"), "code/x.go") {
		t.Errorf("Validate = %v, want it to report the header of code/x.go", p)
	}
}

// TestTheRepoGoUnitsHaveTheirHeaders checks every Go code file of a unit from phase 12 on that
// exists, as if all phases were built: this is what keeps the header when built_phase is raised.
func TestTheRepoGoUnitsHaveTheirHeaders(t *testing.T) {
	c, probs := Load("../..")
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	c.Paths.BuiltPhase = 99
	checked := 0
	for _, u := range c.Units {
		if u.Code != nil && strings.HasSuffix(u.Code.File, ".go") && u.Code.Phase >= recordedFromPhase && fileExists(c.Root, u.Code.File) {
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("no unit with a Go code file from phase 12 exists; core/outcome/outcome.go should be one")
	}
	if p := validateGoHeaders(c); len(p) != 0 {
		t.Errorf("Go headers: %v", p)
	}
}

func TestARecordedTraceIsAKnownSourceAndSaysSo(t *testing.T) {
	u := Unit{ID: "u"}
	steps := []Step{{N: 1, Actor: "code", Name: "n"}}
	if p := validateTrace(u, "with", Trace{Source: "recorded", Steps: steps, Outcome: "o"}); len(p) != 0 {
		t.Errorf("recorded source: %v, want accepted", p)
	}
	if p := validateTrace(u, "with", Trace{Source: "invented", Steps: steps, Outcome: "o"}); len(p) != 1 {
		t.Errorf("unknown source: %v, want rejected", p)
	}
	if got := sourceNote("recorded"); strings.Contains(got, "scripted") || strings.Contains(got, "hand-written") {
		t.Errorf("sourceNote(recorded) = %q, must not call it scripted or hand-written", got)
	}
}
