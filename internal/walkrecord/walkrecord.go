// Package walkrecord records a unit's two traces from a Go walk test and keeps them in the unit's
// JSON file (docs/learn/units/<id>.json). A walk test builds the traces from a real run, then
// calls Check: it fails when the committed traces are stale, and rewrites them under -update.
package walkrecord

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// Step is one record of a walk, in the shape of a step of the unit's traces.
type Step struct {
	N      int    `json:"n"`
	Actor  string `json:"actor"`
	Name   string `json:"name"`
	Mark   string `json:"mark,omitempty"`
	Input  string `json:"input"`
	Output string `json:"output"`
	Note   string `json:"note"`
}

// Trace is one side of the unit: the steps and what they show.
type Trace struct {
	Source  string `json:"source"`
	Steps   []Step `json:"steps"`
	Outcome string `json:"outcome"`
}

// Traces are the two sides of a unit.
type Traces struct {
	Without Trace `json:"without"`
	With    Trace `json:"with"`
}

// Recorder numbers the steps of one side.
type Recorder struct{ steps []Step }

// Add appends a step. mark is the flow token the step belongs to, or "".
func (r *Recorder) Add(actor, name, mark, in, out string) {
	r.steps = append(r.steps, Step{N: len(r.steps) + 1, Actor: actor, Name: name, Mark: mark, Input: in, Output: out})
}

// Trace closes the side with what it shows. Its source is "recorded".
func (r *Recorder) Trace(outcome string) Trace {
	return Trace{Source: "recorded", Steps: r.steps, Outcome: outcome}
}

// Check logs the traces. With update it rewrites the traces of the unit at path; without, it
// fails when the unit's committed traces differ from got, naming regenerate as the command to run.
func Check(t *testing.T, path string, got Traces, update bool, regenerate string) {
	t.Helper()
	sides := []struct {
		name  string
		trace Trace
	}{{"without", got.Without}, {"with", got.With}}
	for _, side := range sides {
		for _, s := range side.trace.Steps {
			t.Logf("%s %d %s %s: %s -> %s", side.name, s.N, s.Actor, s.Name, s.Input, s.Output)
		}
		t.Logf("%s outcome: %s", side.name, side.trace.Outcome)
	}
	if update {
		if err := write(path, got); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var unit struct {
		Traces *Traces `json:"traces"`
	}
	if err := json.Unmarshal(raw, &unit); err != nil {
		t.Fatal(err)
	}
	if unit.Traces == nil || !reflect.DeepEqual(*unit.Traces, got) {
		t.Fatalf("the traces of %s are stale; run: %s", path, regenerate)
	}
}

// write replaces the unit's traces, keeping its other fields in their order; a unit with none
// gets them after eval.
func write(path string, tr Traces) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	keys, err := topLevelKeys(raw)
	if err != nil {
		return err
	}
	if _, has := doc["traces"]; !has {
		keys = withTraces(keys)
	}
	var enc bytes.Buffer
	e := json.NewEncoder(&enc)
	e.SetEscapeHTML(false)
	if err := e.Encode(tr); err != nil {
		return err
	}
	doc["traces"] = bytes.TrimSpace(enc.Bytes())
	var compact bytes.Buffer
	compact.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			compact.WriteByte(',')
		}
		name, _ := json.Marshal(k)
		compact.Write(name)
		compact.WriteByte(':')
		compact.Write(doc[k])
	}
	compact.WriteByte('}')
	var out bytes.Buffer
	if err := json.Indent(&out, compact.Bytes(), "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	return os.WriteFile(path, out.Bytes(), 0o644)
}

// withTraces puts "traces" after "eval", or last when the unit has no eval.
func withTraces(keys []string) []string {
	for i, k := range keys {
		if k == "eval" {
			return append(keys[:i+1], append([]string{"traces"}, keys[i+1:]...)...)
		}
	}
	return append(keys, "traces")
}

// topLevelKeys lists the keys of a JSON object in file order.
func topLevelKeys(raw []byte) ([]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	var keys []string
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return nil, err
		}
		keys = append(keys, k.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil, err
		}
	}
	return keys, nil
}
