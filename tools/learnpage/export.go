package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const exportSource = "agent-approval-gate"

// ExportResult is a Measurement without the file paths and case names that only a checkout of this repository can resolve.
type ExportResult struct {
	Metric       string   `json:"metric"`
	With         float64  `json:"with"`
	Without      float64  `json:"without"`
	Better       string   `json:"better"`
	N            int      `json:"n"`
	Verdict      string   `json:"verdict"`
	DecidedBy    string   `json:"decided_by"`
	Ceiling      bool     `json:"ceiling"`
	CostWith     *float64 `json:"cost_with"`
	CostWithout  *float64 `json:"cost_without"`
	P95WithMs    int      `json:"p95_with_ms"`
	P95WithoutMs int      `json:"p95_without_ms"`
}

// ExportUnit is the whitelist of unit fields that are published. A field added to Unit is not published
// until it is added here.
type ExportUnit struct {
	ID           string        `json:"id"`
	Title        string        `json:"title"`
	Aliases      []string      `json:"aliases"`
	Sources      Sources       `json:"sources"`
	Path         string        `json:"path"`
	Requires     []string      `json:"requires"`
	Problem      string        `json:"problem"`
	Flow         []string      `json:"flow"`
	Cost         string        `json:"cost"`
	NotFor       string        `json:"not_for"`
	ConfusedWith []Confusion   `json:"confused_with"`
	Switch       string        `json:"switch"`
	Scenario     *Scenario     `json:"scenario"`
	Traces       *Traces       `json:"traces"`
	Checks       []Check       `json:"checks"`
	Pitch        *Pitch        `json:"pitch"`
	OutOfScope   *string       `json:"out_of_scope"`
	CodeLabel    string        `json:"code_label"`
	EvalRef      string        `json:"eval_ref"`
	State        State         `json:"state"`
	Result       *ExportResult `json:"result"`
	Loss         bool          `json:"loss"`
}

// ExportBundle is bundle.json.
type ExportBundle struct {
	Schema int          `json:"schema"`
	Source string       `json:"source"`
	Paths  []PathDef    `json:"paths"`
	Units  []ExportUnit `json:"units"`
}

// ExportManifest is manifest.json.
type ExportManifest struct {
	Schema       int    `json:"schema"`
	Source       string `json:"source"`
	Commit       string `json:"commit"`
	BundleSHA256 string `json:"bundle_sha256"`
	Units        int    `json:"units"`
}

func exportResult(m *Measurement) *ExportResult {
	if m == nil {
		return nil
	}
	return &ExportResult{
		Metric: m.Metric, With: m.With, Without: m.Without, Better: m.Better, N: m.N,
		Verdict: m.Verdict, DecidedBy: m.DecidedBy, Ceiling: m.Ceiling,
		CostWith: m.CostWith, CostWithout: m.CostWithout,
		P95WithMs: m.P95WithMs, P95WithoutMs: m.P95WithoutMs,
	}
}

func exportUnit(v UnitView) ExportUnit {
	e := ExportUnit{
		ID: v.ID, Title: v.Title, Aliases: v.Aliases, Sources: v.Sources, Path: v.Path, Requires: v.Requires,
		Problem: v.Problem, Flow: v.Flow, Cost: v.Cost, NotFor: v.NotFor, ConfusedWith: v.ConfusedWith,
		Switch: v.Switch, Scenario: v.Scenario, Traces: v.Traces, Checks: v.Checks, Pitch: v.Pitch,
		OutOfScope: v.OutOfScope, State: v.State, Result: exportResult(v.UnitState.Result), Loss: v.UnitState.Loss,
	}
	if v.Code != nil {
		e.CodeLabel = v.Code.File
	}
	if v.Eval != nil {
		e.EvalRef = v.Eval.Ref
	}
	return e
}

// BuildBundle assembles the bundle with units sorted by id and paths by order.
func BuildBundle(c *Corpus) (ExportBundle, error) {
	views, err := Views(c)
	if err != nil {
		return ExportBundle{}, err
	}
	units := make([]ExportUnit, 0, len(views))
	for _, v := range views {
		units = append(units, exportUnit(v))
	}
	sort.Slice(units, func(i, j int) bool { return units[i].ID < units[j].ID })
	paths := append([]PathDef(nil), c.Paths.Paths...)
	sort.SliceStable(paths, func(i, j int) bool { return paths[i].Order < paths[j].Order })
	return ExportBundle{Schema: 1, Source: exportSource, Paths: paths, Units: units}, nil
}

// marshalIndent writes 2-space JSON with a trailing newline. HTML escaping is off so the bytes on disk
// hold the same text the leak check reads.
func marshalIndent(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// leakHits names each unit (or "paths") whose published text contains a leak word.
func leakHits(b ExportBundle, words []string) []string {
	var hits []string
	check := func(where string, v any) {
		raw, _ := marshalIndent(v)
		hits = append(hits, textHits(where, raw, words)...)
	}
	check("paths", b.Paths)
	for _, u := range b.Units {
		check("unit "+u.ID, u)
	}
	return hits
}

// textHits names each deny word found in raw, case-insensitively.
func textHits(where string, raw []byte, words []string) []string {
	var hits []string
	low := strings.ToLower(string(raw))
	for _, w := range words {
		if strings.Contains(low, w) {
			hits = append(hits, fmt.Sprintf("%s: contains %q", where, w))
		}
	}
	return hits
}

// loadDeny reads the deny list: one word per line, blank lines and # lines ignored, lower-cased.
func loadDeny(path string) ([]string, error) {
	if path == "" {
		return nil, fmt.Errorf("learnpage: -export needs -deny <file>")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("learnpage: deny list: %w", err)
	}
	var words []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			words = append(words, strings.ToLower(line))
		}
	}
	if len(words) == 0 {
		return nil, fmt.Errorf("learnpage: deny list %s has no words", path)
	}
	return words, nil
}

// runExport writes bundle.json and manifest.json into dir, or writes nothing and returns 1.
func runExport(root, dir, commit, deny string, stdout, stderr io.Writer) int {
	if dir == "" || commit == "" {
		fmt.Fprintln(stderr, "learnpage: -export <dir> and -commit <sha> go together")
		return 1
	}
	words, err := loadDeny(deny)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	c, problems := Load(root)
	problems = append(problems, Validate(c)...)
	if len(problems) > 0 {
		return report(stderr, problems)
	}
	bundle, err := BuildBundle(c)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	data, err := marshalIndent(bundle)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	sum := sha256.Sum256(data)
	manifest, err := marshalIndent(ExportManifest{Schema: 1, Source: exportSource, Commit: commit,
		BundleSHA256: hex.EncodeToString(sum[:]), Units: len(bundle.Units)})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	// Per-unit hits say where a word is; the whole-file checks are the backstop for every written byte.
	hits := leakHits(bundle, words)
	hits = append(hits, textHits("bundle.json", data, words)...)
	hits = append(hits, textHits("manifest.json", manifest, words)...)
	if len(hits) > 0 {
		return report(stderr, hits)
	}
	if err := writeExport(dir, data, manifest); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "learnpage: exported %d units to %s\n", len(bundle.Units), dir)
	return 0
}

func writeExport(dir string, bundle, manifest []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "bundle.json"), bundle, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "manifest.json"), manifest, 0o644)
}
