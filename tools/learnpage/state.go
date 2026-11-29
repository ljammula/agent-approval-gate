package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// State is derived, never written in a unit.
type State string

// The three states a pattern can be in.
const (
	StateConcept     State = "concept"
	StateImplemented State = "implemented"
	StateMeasured    State = "measured"
)

const resultsFile = "evals/results/patterns.json"

// ResultFiles are the two result files of a with/without pair, relative to the repo root.
type ResultFiles struct {
	With    string `json:"with"`
	Without string `json:"without"`
}

// Measurement is one entry of evals/results/patterns.json, keyed by unit id. The file is written by
// tools/evalsreport and never by hand; the numbers can be recomputed from Sources.
type Measurement struct {
	Metric       string      `json:"metric"`
	With         float64     `json:"with"`
	Without      float64     `json:"without"`
	Better       string      `json:"better"` // "higher" or "lower"
	N            int         `json:"n"`
	Verdict      string      `json:"verdict"`    // "win", "loss" or "tie"
	DecidedBy    string      `json:"decided_by"` // "passes", "cost", "none" or "opposed": what made the verdict
	Ceiling      bool        `json:"ceiling"`    // both arms passed every run: the probes could not show a gain
	CostWith     *float64    `json:"cost_with"`
	CostWithout  *float64    `json:"cost_without"`
	P95WithMs    int         `json:"p95_with_ms"`
	P95WithoutMs int         `json:"p95_without_ms"`
	Cases        []string    `json:"cases"`
	Sources      ResultFiles `json:"sources"`
}

// Loss is true when the verdict is a loss: worse on the decision, or equal and dearer.
func (m Measurement) Loss() bool {
	return m.Verdict == "loss"
}

// UnitState is the derived state plus what the page may link.
type UnitState struct {
	State    State        `json:"state"`
	CodeLive bool         `json:"code_live"`
	EvalLive bool         `json:"eval_live"`
	Result   *Measurement `json:"result,omitempty"`
	Loss     bool         `json:"loss,omitempty"`
}

func fileExists(root, rel string) bool {
	if rel == "" {
		return false
	}
	fi, err := os.Stat(filepath.Join(root, rel))
	return err == nil && fi.Mode().IsRegular()
}

// LoadResults reads the measured results; an absent file means none.
func LoadResults(root string) (map[string]Measurement, error) {
	data, err := os.ReadFile(filepath.Join(root, resultsFile))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]Measurement{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]Measurement{}
	if err := decodeStrict(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// DeriveState decides concept, implemented or measured for one unit.
func DeriveState(root string, u Unit, results map[string]Measurement) UnitState {
	st := UnitState{State: StateConcept}
	if u.Code != nil {
		st.CodeLive = fileExists(root, u.Code.File)
	}
	if u.Eval != nil {
		st.EvalLive = fileExists(root, u.Eval.File)
	}
	if st.CodeLive && st.EvalLive {
		st.State = StateImplemented
	}
	if m, ok := results[u.ID]; ok && st.State == StateImplemented && sourcesExist(root, m) {
		st.State = StateMeasured
		st.Result = &m
		st.Loss = m.Loss()
	}
	return st
}

var measurementRequired = []string{
	"metric", "with", "without", "better", "n", "verdict", "decided_by", "ceiling", "cost_with", "cost_without",
	"p95_with_ms", "p95_without_ms", "cases", "sources",
}

var verdicts = map[string]bool{"win": true, "loss": true, "tie": true}

var decidedBys = map[string]bool{"passes": true, "cost": true, "none": true, "opposed": true}

// resultProblems checks every entry of the results file: a known, implemented unit and an honest shape.
func resultProblems(root string, known func(id string) (Unit, bool)) []string {
	data, err := os.ReadFile(filepath.Join(root, resultsFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return []string{fmt.Sprintf("%s: %v", resultsFile, err)}
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return []string{fmt.Sprintf("%s: schema: %v", resultsFile, err)}
	}
	ids := make([]string, 0, len(raw))
	for id := range raw {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var p []string
	for _, id := range ids {
		p = append(p, entryProblems(root, id, raw[id], known)...)
	}
	return p
}

func entryProblems(root, id string, entry json.RawMessage, known func(string) (Unit, bool)) []string {
	where := fmt.Sprintf("%s: %q", resultsFile, id)
	// A variant's pair (the same pattern on another model setting) is keyed "<unit>@<variant>"; it is checked
	// like any entry but never stands for the unit, which DeriveState looks up by the plain id.
	unit, variant, hasVariant := strings.Cut(id, "@")
	if hasVariant && variant == "" {
		return []string{where + ": the variant after @ is empty"}
	}
	u, ok := known(unit)
	if !ok {
		return []string{where + " is not a known unit"}
	}
	if miss := missingKeys(entry, measurementRequired); len(miss) > 0 {
		return []string{fmt.Sprintf("%s: missing required field %q", where, miss[0])}
	}
	var m Measurement
	if err := decodeStrict(entry, &m); err != nil {
		return []string{fmt.Sprintf("%s: schema: %v", where, err)}
	}
	var p []string
	if m.Better != "higher" && m.Better != "lower" {
		p = append(p, fmt.Sprintf("%s: better %q must be higher or lower", where, m.Better))
	}
	if m.N <= 0 {
		p = append(p, fmt.Sprintf("%s: n must be greater than 0", where))
	}
	if !verdicts[m.Verdict] {
		p = append(p, fmt.Sprintf("%s: verdict %q must be win, loss or tie", where, m.Verdict))
	}
	if !decidedBys[m.DecidedBy] {
		p = append(p, fmt.Sprintf("%s: decided_by %q must be passes, cost, none or opposed", where, m.DecidedBy))
	}
	if len(m.Cases) == 0 {
		p = append(p, fmt.Sprintf("%s: cases must name at least one case", where))
	}
	if st := DeriveState(root, u, nil); st.State != StateImplemented {
		p = append(p, fmt.Sprintf("%s is measured but not implemented (code and eval files must exist)", where))
	}
	return append(p, sourceProblems(root, where, unit, variant, m)...)
}
