package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Sources names where a pattern is described. Gulli is null when the chapter is not certain.
type Sources struct {
	Gulli     *int    `json:"gulli"`
	Anthropic *string `json:"anthropic"`
}

// Confusion points at a neighbouring pattern and states the mechanism that differs.
type Confusion struct {
	ID         string `json:"id"`
	Difference string `json:"difference"`
}

// Scenario ties a pattern to one example business.
type Scenario struct {
	Example string `json:"example"`
	Text    string `json:"text"`
}

// Code names the file that implements the pattern and the plan phase that builds it.
type Code struct {
	File  string `json:"file"`
	Phase int    `json:"phase"`
}

// Eval names the eval case, the command that walks it and the file that holds it.
type Eval struct {
	Ref  string `json:"ref"`
	Walk string `json:"walk"`
	File string `json:"file"`
}

// Step is one move in a trace.
type Step struct {
	N      int    `json:"n"`
	Actor  string `json:"actor"`
	Name   string `json:"name"`
	Mark   string `json:"mark,omitempty"`
	Input  string `json:"input"`
	Output string `json:"output"`
	Note   string `json:"note"`
}

// Trace is one side of the without/with comparison.
type Trace struct {
	Source  string `json:"source"`
	Steps   []Step `json:"steps"`
	Outcome string `json:"outcome"`
}

// Traces holds both sides.
type Traces struct {
	Without Trace `json:"without"`
	With    Trace `json:"with"`
}

// Option is one answer to a check, with the reason it is right or wrong.
type Option struct {
	Text    string `json:"text"`
	Correct bool   `json:"correct"`
	Why     string `json:"why"`
}

// Check is a multiple-choice question.
type Check struct {
	Question string   `json:"question"`
	Options  []Option `json:"options"`
}

// Pitch is the explain-it-to-a-customer exercise.
type Pitch struct {
	Prompt string   `json:"prompt"`
	Rubric []string `json:"rubric"`
}

// Unit is one pattern lesson. State is never stored here; it is derived.
type Unit struct {
	ID           string      `json:"id"`
	Title        string      `json:"title"`
	Aliases      []string    `json:"aliases"`
	Sources      Sources     `json:"sources"`
	Path         string      `json:"path"`
	Requires     []string    `json:"requires"`
	Problem      string      `json:"problem"`
	Flow         []string    `json:"flow"`
	Cost         string      `json:"cost"`
	NotFor       string      `json:"not_for"`
	ConfusedWith []Confusion `json:"confused_with"`
	Switch       string      `json:"switch"`
	Scenario     *Scenario   `json:"scenario"`
	Code         *Code       `json:"code"`
	Eval         *Eval       `json:"eval"`
	Traces       *Traces     `json:"traces,omitempty"`
	Checks       []Check     `json:"checks"`
	Pitch        *Pitch      `json:"pitch,omitempty"`
	OutOfScope   *string     `json:"out_of_scope"`
}

// ChoosingScenario is a "which pattern, or none?" question on the Choosing path.
type ChoosingScenario struct {
	ID      string   `json:"id"`
	Text    string   `json:"text"`
	Options []Option `json:"options"`
}

// PathDef is one learning path.
type PathDef struct {
	ID        string             `json:"id"`
	Title     string             `json:"title"`
	Order     int                `json:"order"`
	Units     []string           `json:"units"`
	Requires  []string           `json:"requires"`
	Summary   string             `json:"summary,omitempty"`
	Scenarios []ChoosingScenario `json:"scenarios,omitempty"`
}

// PathsFile is docs/learn/paths.json. BuiltPhase is the highest plan phase merged.
type PathsFile struct {
	BuiltPhase int       `json:"built_phase"`
	Paths      []PathDef `json:"paths"`
}

// Corpus is everything the generator reads.
type Corpus struct {
	Root  string
	Paths PathsFile
	Units []Unit // path order, then order within the path
	ByID  map[string]Unit
}

var unitRequired = []string{"id", "title", "aliases", "sources", "path", "requires", "problem", "flow",
	"cost", "not_for", "confused_with", "switch", "scenario", "code", "eval", "checks", "out_of_scope"}

var pathsRequired = []string{"built_phase", "paths"}

var pathRequired = []string{"id", "title", "order", "units", "requires"}

// decodeStrict rejects unknown fields and wrong types.
func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("trailing data after the JSON value")
	}
	return nil
}

// missingKeys lists required keys absent from the top-level object in data.
func missingKeys(data []byte, keys []string) []string {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil
	}
	var out []string
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			out = append(out, k)
		}
	}
	return out
}

func loadUnit(root, file string) (Unit, []string) {
	rel := filepath.ToSlash(file)
	data, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		return Unit{}, []string{fmt.Sprintf("%s: %v", rel, err)}
	}
	if miss := missingKeys(data, unitRequired); len(miss) > 0 {
		return Unit{}, []string{fmt.Sprintf("%s: missing required field %q", rel, strings.Join(miss, `", "`))}
	}
	var u Unit
	if err := decodeStrict(data, &u); err != nil {
		return Unit{}, []string{fmt.Sprintf("%s: schema: %v", rel, err)}
	}
	return u, nil
}

func loadPaths(root string) (PathsFile, []string) {
	const rel = "docs/learn/paths.json"
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return PathsFile{}, []string{fmt.Sprintf("%s: %v", rel, err)}
	}
	if miss := missingKeys(data, pathsRequired); len(miss) > 0 {
		return PathsFile{}, []string{fmt.Sprintf("%s: missing required field %q", rel, strings.Join(miss, `", "`))}
	}
	var pf PathsFile
	if err := decodeStrict(data, &pf); err != nil {
		return PathsFile{}, []string{fmt.Sprintf("%s: schema: %v", rel, err)}
	}
	var probs []string
	var raw struct {
		Paths []json.RawMessage `json:"paths"`
	}
	_ = json.Unmarshal(data, &raw)
	for i, p := range raw.Paths {
		if miss := missingKeys(p, pathRequired); len(miss) > 0 {
			probs = append(probs, fmt.Sprintf("%s: paths[%d]: missing required field %q", rel, i, strings.Join(miss, `", "`)))
		}
	}
	return pf, probs
}

// Load reads paths.json and every unit. Schema problems are returned, not fatal.
func Load(root string) (*Corpus, []string) {
	pf, probs := loadPaths(root)
	files, _ := filepath.Glob(filepath.Join(root, "docs/learn/units/*.json"))
	sort.Strings(files)
	byID := map[string]Unit{}
	for _, f := range files {
		rel, _ := filepath.Rel(root, f)
		u, p := loadUnit(root, rel)
		probs = append(probs, p...)
		if len(p) == 0 {
			byID[u.ID] = u
		}
	}
	c := &Corpus{Root: root, Paths: pf, ByID: byID}
	c.Units = orderUnits(pf, byID)
	return c, probs
}

// orderUnits lists units by path order, then position in the path, then id for strays.
func orderUnits(pf PathsFile, byID map[string]Unit) []Unit {
	paths := append([]PathDef(nil), pf.Paths...)
	sort.SliceStable(paths, func(i, j int) bool { return paths[i].Order < paths[j].Order })
	seen := map[string]bool{}
	var out []Unit
	for _, p := range paths {
		for _, id := range p.Units {
			if u, ok := byID[id]; ok && !seen[id] {
				seen[id] = true
				out = append(out, u)
			}
		}
	}
	var rest []string
	for id := range byID {
		if !seen[id] {
			rest = append(rest, id)
		}
	}
	sort.Strings(rest)
	for _, id := range rest {
		out = append(out, byID[id])
	}
	return out
}
