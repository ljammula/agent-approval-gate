// Command learnpage builds and checks the learning page and the pattern docs.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

func main() {
	root := flag.String("root", ".", "repository root")
	check := flag.Bool("check", false, "verify instead of writing; exit 1 on any problem")
	export := flag.String("export", "", "write bundle.json and manifest.json for the public hub into this directory")
	commit := flag.String("commit", "", "source commit recorded in the manifest (required with -export)")
	deny := flag.String("deny", "", "deny list for -export: one case-insensitive word per line, # comments")
	video := flag.String("video", "", "demo video for -export: copied to video/aag-demo.mp4 with captions from docs/video-script.md")
	flag.Parse()
	if msg := flagProblem(*export, *commit, *deny, *video, *check); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		os.Exit(2)
	}
	if *export != "" || *commit != "" {
		os.Exit(runExport(*root, *export, *commit, *deny, *video, os.Stdout, os.Stderr))
	}
	os.Exit(run(*root, *check, os.Stdout, os.Stderr))
}

// flagProblem names a flag combination that would silently do something other than what was asked.
func flagProblem(export, commit, deny, video string, check bool) string {
	exporting := export != "" || commit != ""
	switch {
	case exporting && check:
		return "learnpage: -check and -export do not go together; -export always writes"
	case !exporting && deny != "":
		return "learnpage: -deny only applies to -export"
	case !exporting && video != "":
		return "learnpage: -video only applies to -export"
	}
	return ""
}

func run(root string, check bool, stdout, stderr io.Writer) int {
	c, problems := Load(root)
	problems = append(problems, Validate(c)...)
	if len(problems) > 0 {
		return report(stderr, problems)
	}
	files, err := Render(c)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if check {
		if stale := staleFiles(root, files); len(stale) > 0 {
			return report(stderr, stale)
		}
		fmt.Fprintf(stdout, "learnpage: %d units, %d files up to date\n", len(c.Units), len(files))
		return 0
	}
	if err := writeFiles(root, files); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "learnpage: wrote %d files\n", len(files))
	return 0
}

func report(w io.Writer, problems []string) int {
	for _, p := range problems {
		fmt.Fprintln(w, p)
	}
	return 1
}

// staleFiles names generated files that differ from disk, and lesson files nothing generates.
func staleFiles(root string, files map[string][]byte) []string {
	var out []string
	for rel, want := range files {
		got, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil || !bytes.Equal(got, want) {
			out = append(out, rel+": generated file is stale, run: go run ./tools/learnpage")
		}
	}
	extra, _ := filepath.Glob(filepath.Join(root, lessonDir, "*.md"))
	for _, f := range extra {
		rel, _ := filepath.Rel(root, f)
		if _, ok := files[filepath.ToSlash(rel)]; !ok {
			out = append(out, filepath.ToSlash(rel)+": no unit generates this file, delete it")
		}
	}
	sort.Strings(out)
	return out
}

func writeFiles(root string, files map[string][]byte) error {
	for rel, data := range files {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
