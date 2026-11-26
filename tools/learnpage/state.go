package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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

// Measurement is one entry of evals/results/patterns.json, keyed by unit id.
type Measurement struct {
	Metric  string  `json:"metric"`
	With    float64 `json:"with"`
	Without float64 `json:"without"`
	Better  string  `json:"better"` // "higher" or "lower"
	N       int     `json:"n"`
}

// Loss is true when the pattern did worse than its baseline.
func (m Measurement) Loss() bool {
	if m.Better == "lower" {
		return m.With > m.Without
	}
	return m.With < m.Without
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
	if m, ok := results[u.ID]; ok && st.State == StateImplemented {
		st.State = StateMeasured
		st.Result = &m
		st.Loss = m.Loss()
	}
	return st
}

var measurementRequired = []string{"metric", "with", "without", "better", "n"}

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
	u, ok := known(id)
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
	if st := DeriveState(root, u, nil); st.State != StateImplemented {
		p = append(p, fmt.Sprintf("%s is measured but not implemented (code and eval files must exist)", where))
	}
	return p
}
