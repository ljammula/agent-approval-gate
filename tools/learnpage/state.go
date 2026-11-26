package main

import (
	"errors"
	"os"
	"path/filepath"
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
	if m, ok := results[u.ID]; ok {
		st.State = StateMeasured
		st.Result = &m
		st.Loss = m.Loss()
	}
	return st
}
