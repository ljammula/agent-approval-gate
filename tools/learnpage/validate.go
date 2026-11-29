package main

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var bracketToken = regexp.MustCompile(`\[[^\]]*\]`)

var actors = map[string]bool{"code": true, "model": true, "tool": true, "person": true, "gate": true}

var sourceKinds = map[string]bool{"illustrative": true, "scripted": true, "recorded": true, "live": true}

// Validate returns every problem found in the corpus; empty means valid.
func Validate(c *Corpus) []string {
	var p []string
	for _, u := range c.Units {
		p = append(p, validateUnit(u)...)
	}
	p = append(p, validatePaths(c)...)
	p = append(p, validateRefs(c)...)
	p = append(p, validateCycles(c)...)
	p = append(p, validateMarks(c)...)
	p = append(p, validateBuilt(c)...)
	p = append(p, validateRecorded(c)...)
	p = append(p, validateGoHeaders(c)...)
	p = append(p, validateResults(c)...)
	return p
}

func unitErr(u Unit, format string, a ...any) string {
	return fmt.Sprintf("docs/learn/units/%s.json: %s", u.ID, fmt.Sprintf(format, a...))
}

func validateUnit(u Unit) []string {
	p := validateCommon(u)
	if u.OutOfScope != nil {
		if strings.TrimSpace(*u.OutOfScope) == "" {
			p = append(p, unitErr(u, "out_of_scope must be a reason or null"))
		}
		return p
	}
	if u.Scenario == nil || u.Code == nil || u.Eval == nil {
		p = append(p, unitErr(u, "scenario, code and eval are required unless out_of_scope is set"))
	}
	if len(u.Checks) == 0 {
		p = append(p, unitErr(u, "needs at least one check"))
	}
	p = append(p, validateFull(u)...)
	if u.Traces != nil {
		p = append(p, validateTrace(u, "without", u.Traces.Without)...)
		p = append(p, validateTrace(u, "with", u.Traces.With)...)
	}
	return p
}

// validateCommon holds the checks every unit gets, in scope or not.
func validateCommon(u Unit) []string {
	var p []string
	if len(u.Flow) == 0 {
		p = append(p, unitErr(u, "flow needs at least one line"))
	}
	for i, ch := range u.Checks {
		p = append(p, validateOptions(unitErr(u, "checks[%d]", i), ch.Options)...)
	}
	return p
}

func validateOptions(where string, opts []Option) []string {
	var p []string
	correct := 0
	for j, o := range opts {
		if o.Why == "" || o.Text == "" {
			p = append(p, fmt.Sprintf("%s: option %d needs text and why", where, j))
		}
		if o.Correct {
			correct++
		}
	}
	if len(opts) < 2 || correct != 1 {
		p = append(p, fmt.Sprintf("%s: needs two or more options and exactly one correct", where))
	}
	return p
}

// validateFull checks a fully written unit: one with traces must also teach with a pitch and
// two checks, so a step-through never ships without them.
func validateFull(u Unit) []string {
	if u.Traces == nil {
		return nil
	}
	var p []string
	if u.Pitch == nil || len(u.Pitch.Rubric) == 0 {
		p = append(p, unitErr(u, "fully written unit needs a pitch with a rubric"))
	}
	if len(u.Checks) < 2 {
		p = append(p, unitErr(u, "fully written unit needs two checks"))
	}
	return p
}

func validateTrace(u Unit, side string, t Trace) []string {
	var p []string
	if !sourceKinds[t.Source] {
		p = append(p, unitErr(u, "traces.%s.source %q is not illustrative, scripted, recorded or live", side, t.Source))
	}
	if len(t.Steps) == 0 || t.Outcome == "" {
		p = append(p, unitErr(u, "traces.%s needs steps and an outcome", side))
	}
	for i, s := range t.Steps {
		if s.N != i+1 {
			p = append(p, unitErr(u, "traces.%s step %d has n=%d, want %d", side, i+1, s.N, i+1))
		}
		if !actors[s.Actor] {
			p = append(p, unitErr(u, "traces.%s step %d: actor %q is not code, model, tool, person or gate", side, s.N, s.Actor))
		}
	}
	return p
}

func validatePaths(c *Corpus) []string {
	var p []string
	paths := map[string]PathDef{}
	for _, d := range c.Paths.Paths {
		paths[d.ID] = d
	}
	inPath := map[string]string{}
	seenPath := map[string]bool{}
	for _, d := range c.Paths.Paths {
		if seenPath[d.ID] {
			p = append(p, fmt.Sprintf("docs/learn/paths.json: duplicate path id %q", d.ID))
		}
		seenPath[d.ID] = true
		for _, r := range d.Requires {
			if _, ok := paths[r]; !ok {
				p = append(p, fmt.Sprintf("docs/learn/paths.json: path %q requires unknown path %q", d.ID, r))
			}
		}
		for _, id := range d.Units {
			if _, ok := c.ByID[id]; !ok {
				p = append(p, fmt.Sprintf("docs/learn/paths.json: path %q lists unknown unit %q", d.ID, id))
			}
			if prev, dup := inPath[id]; dup && prev != d.ID {
				p = append(p, fmt.Sprintf("docs/learn/paths.json: unit %q is listed in more than one path (%q, %q)", id, prev, d.ID))
			}
			inPath[id] = d.ID
		}
		for _, s := range d.Scenarios {
			p = append(p, validateOptions(fmt.Sprintf("docs/learn/paths.json: scenario %q", s.ID), s.Options)...)
		}
	}
	for _, u := range c.Units {
		if inPath[u.ID] != u.Path {
			p = append(p, unitErr(u, "path %q does not match the path that lists it (%q)", u.Path, inPath[u.ID]))
		}
	}
	return p
}

// validateRefs covers check 2, first half: a requires or confused_with names an unknown unit.
func validateRefs(c *Corpus) []string {
	var p []string
	for _, u := range c.Units {
		for _, r := range u.Requires {
			if _, ok := c.ByID[r]; !ok {
				p = append(p, unitErr(u, "requires unknown unit %q", r))
			}
		}
		for _, cw := range u.ConfusedWith {
			if _, ok := c.ByID[cw.ID]; !ok {
				p = append(p, unitErr(u, "confused_with unknown unit %q", cw.ID))
			}
		}
	}
	return p
}

// validateCycles covers check 2, second half: prerequisites must not loop.
func validateCycles(c *Corpus) []string {
	const (
		white = iota
		grey
		black
	)
	color := map[string]int{}
	var p []string
	var visit func(id string, stack []string)
	visit = func(id string, stack []string) {
		color[id] = grey
		stack = append(stack, id)
		for _, r := range c.ByID[id].Requires {
			if _, ok := c.ByID[r]; !ok {
				continue
			}
			switch color[r] {
			case grey:
				p = append(p, fmt.Sprintf("prerequisite cycle: %s -> %s", strings.Join(stack, " -> "), r))
			case white:
				visit(r, stack)
			}
		}
		color[id] = black
	}
	ids := make([]string, 0, len(c.ByID))
	for id := range c.ByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if color[id] == white {
			visit(id, nil)
		}
	}
	return p
}

// validateMarks covers check 3: a step's mark appears exactly once across the flow lines.
func validateMarks(c *Corpus) []string {
	var p []string
	for _, u := range c.Units {
		if u.Traces == nil {
			continue
		}
		tokens := flowTokens(u.Flow)
		for side, t := range map[string]Trace{"without": u.Traces.Without, "with": u.Traces.With} {
			for _, s := range t.Steps {
				if n := tokens[s.Mark]; s.Mark != "" && n != 1 {
					p = append(p, unitErr(u, "traces.%s step %d: mark %q found %d times in flow, want exactly once", side, s.N, s.Mark, n))
				}
			}
		}
	}
	sort.Strings(p)
	return p
}

// validateBuilt covers check 4: a unit whose phase is already merged must have its files.
func validateBuilt(c *Corpus) []string {
	var p []string
	for _, u := range c.Units {
		if u.Code == nil || u.Eval == nil || u.Code.Phase > c.Paths.BuiltPhase {
			continue
		}
		if !fileExists(c.Root, u.Code.File) {
			p = append(p, unitErr(u, "phase %d is built but code.file %q does not exist", u.Code.Phase, u.Code.File))
		}
		if !fileExists(c.Root, u.Eval.File) {
			p = append(p, unitErr(u, "phase %d is built but eval file %q does not exist", u.Code.Phase, u.Eval.File))
		}
	}
	return p
}

// recordedFromPhase is the first plan phase whose units replay a recorded trace (`aag walk --write`).
const recordedFromPhase = 12

// validateRecorded covers check 5: a built unit from phase 12 on has no hand-written trace left.
func validateRecorded(c *Corpus) []string {
	var p []string
	for _, u := range c.Units {
		if u.Code == nil || u.Eval == nil || u.Traces == nil || u.Code.Phase < recordedFromPhase || u.Code.Phase > c.Paths.BuiltPhase {
			continue
		}
		for side, t := range map[string]Trace{"without": u.Traces.Without, "with": u.Traces.With} {
			if t.Source == "illustrative" {
				p = append(p, unitErr(u, "phase %d is built, so traces.%s must be recorded (make walk-record), not illustrative", u.Code.Phase, side))
			}
		}
	}
	sort.Strings(p)
	return p
}

// flowTokens counts each bracketed token, such as "[3 decide]", across the flow lines.
func flowTokens(flow []string) map[string]int {
	out := map[string]int{}
	for _, line := range flow {
		for _, tok := range bracketToken.FindAllString(line, -1) {
			out[tok]++
		}
	}
	return out
}

// validateResults covers the honesty of evals/results/patterns.json.
func validateResults(c *Corpus) []string {
	return resultProblems(c.Root, func(id string) (Unit, bool) {
		u, ok := c.ByID[id]
		return u, ok
	})
}
