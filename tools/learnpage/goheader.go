package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// headerSections are the sections of the teaching header, in the order they must appear.
var headerSections = []string{"Pattern:", "Problem:", "Flow:", "Switch:", "Scenario:", "Cost:", "Not for:", "Eval:", "Walk:"}

// validateGoHeaders covers check 6: a built unit from phase 12 on whose code file is Go opens
// that file with the nine-section teaching header (the Python files have the same check in
// aag/tests/test_headers.py). A file that does not exist is validateBuilt's problem.
func validateGoHeaders(c *Corpus) []string {
	var p []string
	for _, u := range c.Units {
		if u.Code == nil || u.Eval == nil || !strings.HasSuffix(u.Code.File, ".go") ||
			u.Code.Phase < recordedFromPhase || u.Code.Phase > c.Paths.BuiltPhase || !fileExists(c.Root, u.Code.File) {
			continue
		}
		src, err := os.ReadFile(filepath.Join(c.Root, u.Code.File))
		if err != nil {
			p = append(p, unitErr(u, "code.file %q: %v", u.Code.File, err))
			continue
		}
		for _, why := range headerProblems(string(src)) {
			p = append(p, unitErr(u, "code.file %q: %s", u.Code.File, why))
		}
	}
	return p
}

// headerProblems checks the first comment block of a Go file that starts with "// Pattern:".
func headerProblems(src string) []string {
	lines := headerBlock(src)
	if lines == nil {
		return []string{`has no header comment starting with "// Pattern:"`}
	}
	at := map[string]int{}
	for i, l := range lines {
		for _, s := range headerSections {
			if _, seen := at[s]; !seen && strings.HasPrefix(l, s) {
				at[s] = i
			}
		}
	}
	var p []string
	last := -1
	for _, s := range headerSections {
		i, ok := at[s]
		switch {
		case !ok:
			p = append(p, fmt.Sprintf("header is missing the %q section", s))
		case i < last:
			p = append(p, fmt.Sprintf("header section %q is out of sequence", s))
		default:
			last = i
		}
	}
	if i, ok := at["Problem:"]; ok && !strings.Contains(strings.Join(lines[:i], "\n"), "Sources:") {
		p = append(p, `header must name its "Sources:" before "Problem:"`)
	}
	return p
}

// headerBlock is the run of // comment lines that begins at the first line starting with
// "// Pattern:", each without its "// " marker; nil when there is none.
func headerBlock(src string) []string {
	var out []string
	for _, l := range strings.Split(src, "\n") {
		if out == nil && !strings.HasPrefix(l, "// Pattern:") {
			continue
		}
		if !strings.HasPrefix(l, "//") {
			return out
		}
		out = append(out, strings.TrimPrefix(strings.TrimPrefix(l, "//"), " "))
	}
	return out
}
