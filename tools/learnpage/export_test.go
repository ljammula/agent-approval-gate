package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// measuredRoot is the good corpus with beta measured, so the bundle carries a result.
func measuredRoot(t *testing.T) string {
	t.Helper()
	root := copyTree(t, "testdata/good")
	writePair(t, root, "beta", 9, 6)
	writeEntry(t, root, pairMeasurement("win", 9, 6))
	return root
}

func denyFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "deny.txt")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

const denyWords = "# comment\n\nplanted-leak-word\n"

func exportTo(t *testing.T, root, commit string) (string, int, string) {
	t.Helper()
	return exportWithDeny(t, root, commit, denyFile(t, denyWords))
}

func exportWithDeny(t *testing.T, root, commit, deny string) (string, int, string) {
	t.Helper()
	return exportWithVideo(t, root, commit, deny, "")
}

func exportWithVideo(t *testing.T, root, commit, deny, video string) (string, int, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "out")
	var out, errb bytes.Buffer
	code := runExport(root, dir, commit, deny, video, &out, &errb)
	return dir, code, errb.String()
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func keysOf(m map[string]any) map[string]bool {
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out
}

func TestExportBundleWhitelist(t *testing.T) {
	dir, code, msg := exportTo(t, measuredRoot(t), "abc123")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, msg)
	}
	var b struct {
		Schema int              `json:"schema"`
		Source string           `json:"source"`
		Paths  []any            `json:"paths"`
		Units  []map[string]any `json:"units"`
	}
	if err := json.Unmarshal(readFile(t, filepath.Join(dir, "bundle.json")), &b); err != nil {
		t.Fatal(err)
	}
	if b.Schema != 1 || b.Source != "agent-approval-gate" || len(b.Paths) == 0 || len(b.Units) != 2 {
		t.Fatalf("bundle header = %+v", b)
	}
	if b.Units[0]["id"] != "alpha" || b.Units[1]["id"] != "beta" {
		t.Fatalf("units not sorted by id: %v, %v", b.Units[0]["id"], b.Units[1]["id"])
	}
	want := strings.Fields(`id title aliases sources path requires problem flow cost not_for confused_with switch
		scenario traces checks pitch out_of_scope code_label eval_ref state result loss`)
	for _, u := range b.Units {
		got := keysOf(u)
		for _, k := range want {
			if !got[k] {
				t.Errorf("unit %v lacks key %q", u["id"], k)
			}
			delete(got, k)
		}
		for k := range got {
			t.Errorf("unit %v has unlisted key %q", u["id"], k)
		}
	}
	beta := b.Units[1]
	if beta["state"] != "measured" || beta["code_label"] == "" || beta["eval_ref"] == "" {
		t.Fatalf("beta = %v", beta)
	}
	res, ok := beta["result"].(map[string]any)
	if !ok {
		t.Fatalf("beta result = %v", beta["result"])
	}
	if res["verdict"] != "win" {
		t.Fatalf("result = %v", res)
	}
	if _, has := res["sources"]; has {
		t.Error("result carries sources")
	}
	if _, has := res["cases"]; has {
		t.Error("result carries cases")
	}
	alpha := b.Units[0]
	if alpha["result"] != nil {
		t.Fatalf("alpha result = %v", alpha["result"])
	}
}

func TestExportDeterministicAndManifestHash(t *testing.T) {
	root := measuredRoot(t)
	d1, code, msg := exportTo(t, root, "abc123")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, msg)
	}
	d2, _, _ := exportTo(t, root, "abc123")
	for _, f := range []string{"bundle.json", "manifest.json"} {
		if !bytes.Equal(readFile(t, filepath.Join(d1, f)), readFile(t, filepath.Join(d2, f))) {
			t.Errorf("%s differs between runs", f)
		}
	}
	bundle := readFile(t, filepath.Join(d1, "bundle.json"))
	if !bytes.HasSuffix(bundle, []byte("}\n")) {
		t.Error("bundle lacks the trailing newline")
	}
	sum := sha256.Sum256(bundle)
	var m ExportManifest
	if err := json.Unmarshal(readFile(t, filepath.Join(d1, "manifest.json")), &m); err != nil {
		t.Fatal(err)
	}
	if m.BundleSHA256 != hex.EncodeToString(sum[:]) || m.Commit != "abc123" || m.Units != 2 || m.Schema != 1 || m.Source != "agent-approval-gate" {
		t.Fatalf("manifest = %+v", m)
	}
}

func TestExportRefusesLeakWord(t *testing.T) {
	root := measuredRoot(t)
	path := filepath.Join(root, "docs/learn/units/alpha.json")
	data := readFile(t, path)
	var u map[string]any
	if err := json.Unmarshal(data, &u); err != nil {
		t.Fatal(err)
	}
	u["problem"] = "Built for PLANTED-Leak-Word drivers"
	out, _ := json.Marshal(u)
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
	dir, code, msg := exportTo(t, root, "abc123")
	if code != 1 || !strings.Contains(msg, "unit alpha") || !strings.Contains(msg, "planted-leak-word") {
		t.Fatalf("exit %d, output %q", code, msg)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("export wrote files despite the leak: %v", err)
	}
}

// A deny word with an HTML-escapable character, planted in nested check text, is still caught.
func TestExportRefusesLeakWordInNestedText(t *testing.T) {
	root := measuredRoot(t)
	path := filepath.Join(root, "docs/learn/units/alpha.json")
	before := string(readFile(t, path))
	after := strings.Replace(before, `"question": "q"`, `"question": "q R&D planted-leak-word"`, 1)
	if after == before {
		t.Fatal("fixture has no check question to plant into")
	}
	if err := os.WriteFile(path, []byte(after), 0o644); err != nil {
		t.Fatal(err)
	}
	dir, code, msg := exportWithDeny(t, root, "abc123", denyFile(t, "r&d planted-leak-word\n"))
	if code != 1 || !strings.Contains(msg, "unit alpha") || !strings.Contains(msg, "bundle.json") {
		t.Fatalf("exit %d, output %q", code, msg)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("export wrote files despite the leak")
	}
}

func TestExportRefusesLeakWordInCommit(t *testing.T) {
	dir, code, msg := exportTo(t, measuredRoot(t), "planted-leak-word")
	if code != 1 || !strings.Contains(msg, "manifest.json") {
		t.Fatalf("exit %d, output %q", code, msg)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("export wrote files despite the leak")
	}
}

func TestFlagProblem(t *testing.T) {
	for _, c := range []struct {
		export, commit, deny, video string
		check, bad                  bool
	}{
		{"out", "abc", "deny.txt", "", false, false},
		{"", "", "", "", true, false},
		{"", "", "", "", false, false},
		{"out", "abc", "deny.txt", "", true, true},
		{"", "abc", "", "", true, true},
		{"", "", "deny.txt", "", false, true},
		{"out", "abc", "deny.txt", "v.mp4", false, false},
		{"", "", "", "v.mp4", false, true},
	} {
		if got := flagProblem(c.export, c.commit, c.deny, c.video, c.check) != ""; got != c.bad {
			t.Errorf("flagProblem(%q, %q, %q, %v) bad = %v, want %v", c.export, c.commit, c.deny, c.check, got, c.bad)
		}
	}
}

func TestExportNeedsCommit(t *testing.T) {
	dir, code, msg := exportTo(t, measuredRoot(t), "")
	if code != 1 || !strings.Contains(msg, "-commit") {
		t.Fatalf("exit %d, output %q", code, msg)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("export wrote files without a commit")
	}
}

func TestExportDenyListProblems(t *testing.T) {
	root := measuredRoot(t)
	for name, deny := range map[string]string{
		"missing": filepath.Join(t.TempDir(), "absent.txt"),
		"empty":   denyFile(t, "# only a comment\n\n"),
		"unset":   "",
	} {
		t.Run(name, func(t *testing.T) {
			dir, code, msg := exportWithDeny(t, root, "abc123", deny)
			if code != 1 || !strings.Contains(msg, "learnpage:") {
				t.Fatalf("exit %d, output %q", code, msg)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal("export wrote files without a usable deny list")
			}
		})
	}
}

// videoRoot is the measured corpus plus a two-shot video script.
func videoRoot(t *testing.T, caption string) string {
	t.Helper()
	root := measuredRoot(t)
	script := "| Shot | Seconds | What is on screen | Caption |\n|---|---|---|---|\n| 1 | 8 | a | " + caption + " |\n| 2 | 20 | b | Second. |\n"
	if err := os.WriteFile(filepath.Join(root, videoScript), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func fakeMP4(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "demo.mp4")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExportTraceSources(t *testing.T) {
	dir, code, msg := exportTo(t, measuredRoot(t), "abc123")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, msg)
	}
	var b struct {
		TraceSources map[string]string `json:"trace_sources"`
	}
	if err := json.Unmarshal(readFile(t, filepath.Join(dir, "bundle.json")), &b); err != nil {
		t.Fatal(err)
	}
	if len(b.TraceSources) != 4 || b.TraceSources["scripted"] != "recorded from a run with the scripted model" {
		t.Fatalf("trace_sources = %v", b.TraceSources)
	}
	for _, k := range []string{"scripted", "recorded", "live", "illustrative"} {
		if b.TraceSources[k] == "" {
			t.Errorf("no note for %s", k)
		}
	}
}

func TestExportWithVideo(t *testing.T) {
	const content = "fake-mp4"
	dir, code, msg := exportWithVideo(t, videoRoot(t, "First."), "abc123", denyFile(t, denyWords), fakeMP4(t, content))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, msg)
	}
	if got := string(readFile(t, filepath.Join(dir, "video", "aag-demo.mp4"))); got != content {
		t.Fatalf("mp4 = %q", got)
	}
	vtt := string(readFile(t, filepath.Join(dir, "video", "captions.vtt")))
	if !strings.Contains(vtt, "00:00:08.000 --> 00:00:28.000\nSecond.") {
		t.Fatalf("vtt = %q", vtt)
	}
	var m struct {
		Video map[string]any `json:"video"`
	}
	if err := json.Unmarshal(readFile(t, filepath.Join(dir, "manifest.json")), &m); err != nil {
		t.Fatal(err)
	}
	mp4sum := sha256.Sum256([]byte(content))
	vttsum := sha256.Sum256([]byte(vtt))
	want := map[string]any{"file": "video/aag-demo.mp4", "sha256": hex.EncodeToString(mp4sum[:]), "bytes": float64(8),
		"captions": "video/captions.vtt", "captions_sha256": hex.EncodeToString(vttsum[:]), "seconds": float64(28)}
	if len(m.Video) != len(want) {
		t.Fatalf("video = %v", m.Video)
	}
	for k, v := range want {
		if m.Video[k] != v {
			t.Errorf("video.%s = %v, want %v", k, m.Video[k], v)
		}
	}
}

func TestExportVideoRefusals(t *testing.T) {
	deny := denyFile(t, denyWords)
	empty := fakeMP4(t, "")
	for name, c := range map[string]struct{ root, video string }{
		"leak in caption": {videoRoot(t, "has the PLANTED-leak-word inside"), fakeMP4(t, "x")},
		"missing video":   {videoRoot(t, "ok"), filepath.Join(t.TempDir(), "absent.mp4")},
		"empty video":     {videoRoot(t, "ok"), empty},
		"no script":       {measuredRoot(t), fakeMP4(t, "x")},
	} {
		t.Run(name, func(t *testing.T) {
			dir, code, msg := exportWithVideo(t, c.root, "abc123", deny, c.video)
			if code != 1 || !strings.Contains(msg, "learnpage:") && !strings.Contains(msg, "video captions") {
				t.Fatalf("exit %d, output %q", code, msg)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal("export wrote files despite the failure")
			}
		})
	}
}

func TestExportWithoutVideoRemovesStaleVideo(t *testing.T) {
	root := measuredRoot(t)
	dir := filepath.Join(t.TempDir(), "out")
	stale := filepath.Join(dir, "video")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "aag-demo.mp4"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := runExport(root, dir, "abc123", denyFile(t, denyWords), "", &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale video directory survived")
	}
	if strings.Contains(string(readFile(t, filepath.Join(dir, "manifest.json"))), `"video"`) {
		t.Fatal("manifest names a video")
	}
}
