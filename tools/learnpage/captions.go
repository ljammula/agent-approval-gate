package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const videoScript = "docs/video-script.md"

// Shot is one row of the video script's shot table.
type Shot struct {
	Seconds int
	Caption string
}

// parseShots reads the rows of the table whose header is `Shot | Seconds | What is on screen | Caption`.
func parseShots(script string) ([]Shot, error) {
	var shots []Shot
	inTable := false
	for _, line := range strings.Split(script, "\n") {
		cells := tableCells(line)
		switch {
		case cells == nil:
			inTable = false
		case !inTable && len(cells) == 4 && cells[0] == "Shot" && cells[1] == "Seconds" && cells[3] == "Caption":
			inTable = true
		case inTable && strings.HasPrefix(cells[0], "-"):
			// the |---|---| separator row
		case inTable:
			s, err := parseShot(cells)
			if err != nil {
				return nil, err
			}
			shots = append(shots, s)
		}
	}
	if len(shots) == 0 {
		return nil, fmt.Errorf("learnpage: %s has no shot table rows", videoScript)
	}
	return shots, nil
}

// tableCells splits a markdown table row into trimmed cells; nil when the line is not a row.
func tableCells(line string) []string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
		return nil
	}
	parts := strings.Split(strings.Trim(line, "|"), "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func parseShot(cells []string) (Shot, error) {
	if len(cells) != 4 {
		return Shot{}, fmt.Errorf("learnpage: shot %q has %d cells, want 4", cells[0], len(cells))
	}
	secs, err := strconv.Atoi(cells[1])
	if err != nil || secs <= 0 {
		return Shot{}, fmt.Errorf("learnpage: shot %q: Seconds %q is not a positive integer", cells[0], cells[1])
	}
	return Shot{Seconds: secs, Caption: cells[3]}, nil
}

// buildVTT makes a WebVTT file with one cue per shot, each starting where the previous one ends.
func buildVTT(shots []Shot) (vtt []byte, total int) {
	var b strings.Builder
	b.WriteString("WEBVTT\n")
	for _, s := range shots {
		fmt.Fprintf(&b, "\n%s --> %s\n%s\n", vttTime(total), vttTime(total+s.Seconds), vttText(s.Caption))
		total += s.Seconds
	}
	return []byte(b.String()), total
}

// vttText escapes the characters WebVTT cue text gives meaning to.
func vttText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func vttTime(seconds int) string {
	return fmt.Sprintf("%02d:%02d:%02d.000", seconds/3600, seconds/60%60, seconds%60)
}

// loadCaptions reads the shot table under root and returns the VTT bytes and the video length in seconds.
func loadCaptions(root string) ([]byte, int, error) {
	raw, err := os.ReadFile(filepath.Join(root, videoScript))
	if err != nil {
		return nil, 0, fmt.Errorf("learnpage: video script: %w", err)
	}
	shots, err := parseShots(string(raw))
	if err != nil {
		return nil, 0, err
	}
	vtt, total := buildVTT(shots)
	return vtt, total, nil
}
