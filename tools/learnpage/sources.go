package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// resultFile is the part of a live result file (schema live.v2, or an older one) that a measurement is
// recomputed from. It is decoded without DisallowUnknownFields: the file has many more fields.
type resultFile struct {
	Meta struct {
		Without *string `json:"without"`
		Variant *string `json:"variant"`
	} `json:"meta"`
	Runs []struct {
		Case           string `json:"case"`
		Passed         bool   `json:"passed"`
		DecisionPassed *bool  `json:"decision_passed"`
	} `json:"runs"`
}

// sourcesExist reports whether both result files of a measurement are present in the repo.
func sourcesExist(root string, m Measurement) bool {
	return localFile(root, m.Sources.With) && localFile(root, m.Sources.Without)
}

// localFile is a regular file under root: the path must stay inside it.
func localFile(root, rel string) bool {
	return filepath.IsLocal(rel) && fileExists(root, rel)
}

func readResult(root, rel string) (resultFile, error) {
	var r resultFile
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(data, &r)
}

// countPasses counts the runs of the named cases and how many passed on the decision (the strict pass
// for a file from before live.v2, which has no decision pass).
func countPasses(r resultFile, cases map[string]bool) (runs, passed int) {
	for _, run := range r.Runs {
		if !cases[run.Case] {
			continue
		}
		runs++
		ok := run.Passed
		if run.DecisionPassed != nil {
			ok = *run.DecisionPassed
		}
		if ok {
			passed++
		}
	}
	return runs, passed
}

// sourceProblems checks a measurement against the two files it names: both exist, the without arm switched
// off this very unit, and the pass counts recomputed from them equal the entry's.
func sourceProblems(root, where, id, variant string, m Measurement) []string {
	var p []string
	for _, src := range []struct{ name, rel string }{{"with", m.Sources.With}, {"without", m.Sources.Without}} {
		if !localFile(root, src.rel) {
			p = append(p, fmt.Sprintf("%s: sources.%s %q is not a file in the repo", where, src.name, src.rel))
		}
	}
	if len(p) > 0 {
		return p
	}
	with, err := readResult(root, m.Sources.With)
	if err != nil {
		return []string{fmt.Sprintf("%s: sources.with: %v", where, err)}
	}
	without, err := readResult(root, m.Sources.Without)
	if err != nil {
		return []string{fmt.Sprintf("%s: sources.without: %v", where, err)}
	}
	if with.Meta.Without != nil {
		p = append(p, fmt.Sprintf("%s: sources.with is a without arm (meta.without %q)", where, *with.Meta.Without))
	}
	if without.Meta.Without == nil || *without.Meta.Without != id {
		p = append(p, fmt.Sprintf("%s: sources.without must have meta.without %q", where, id))
	}
	for _, src := range []struct {
		name string
		got  *string
	}{{"with", with.Meta.Variant}, {"without", without.Meta.Variant}} {
		got := ""
		if src.got != nil {
			got = *src.got
		}
		if got != variant {
			p = append(p, fmt.Sprintf("%s: sources.%s has meta.variant %q, the entry's variant is %q", where, src.name, got, variant))
		}
	}
	cases := map[string]bool{}
	for _, c := range m.Cases {
		cases[c] = true
	}
	withRuns, withPassed := countPasses(with, cases)
	withoutRuns, withoutPassed := countPasses(without, cases)
	if withRuns != m.N || withoutRuns != m.N {
		p = append(p, fmt.Sprintf("%s: n is %d but the sources hold %d runs with and %d without of its cases", where, m.N, withRuns, withoutRuns))
	}
	if float64(withPassed) != m.With || float64(withoutPassed) != m.Without {
		p = append(p, fmt.Sprintf("%s: the sources pass %d with and %d without, the entry says %g and %g", where, withPassed, withoutPassed, m.With, m.Without))
	}
	return p
}
