package main

import (
	"strings"
	"testing"
)

const shotTable = `# Video script

| Shot | Seconds | What is on screen | Caption |
|---|---|---|---|
| 1 | 8 | Title card | First caption. |
| 2a | 20 | Terminal | Second caption, with: punctuation. |

Notes after the table.
`

func TestBuildVTTFromShotTable(t *testing.T) {
	shots, err := parseShots(shotTable)
	if err != nil {
		t.Fatal(err)
	}
	vtt, total := buildVTT(shots)
	want := "WEBVTT\n\n00:00:00.000 --> 00:00:08.000\nFirst caption.\n\n" +
		"00:00:08.000 --> 00:00:28.000\nSecond caption, with: punctuation.\n"
	if string(vtt) != want || total != 28 {
		t.Fatalf("total %d, vtt:\n%s", total, vtt)
	}
}

func TestVTTTimeAcrossAnHour(t *testing.T) {
	if got := vttTime(3725); got != "01:02:05.000" {
		t.Fatalf("got %s", got)
	}
}

func TestParseShotsRejects(t *testing.T) {
	header := "| Shot | Seconds | What is on screen | Caption |\n|---|---|---|---|\n"
	for name, script := range map[string]string{
		"no table":     "# nothing here\n",
		"empty table":  header,
		"word seconds": header + "| 1 | many | x | c |\n",
		"zero seconds": header + "| 1 | 0 | x | c |\n",
		"negative":     header + "| 1 | -4 | x | c |\n",
		"short row":    header + "| 1 | 5 | c |\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseShots(script); err == nil || !strings.Contains(err.Error(), "learnpage:") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestVTTEscapesCueText(t *testing.T) {
	vtt, _ := buildVTT([]Shot{{Seconds: 1, Caption: "a <b> & c --> d"}})
	want := "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\na &lt;b&gt; &amp; c --&gt; d\n"
	if string(vtt) != want {
		t.Fatalf("got %q, want %q", vtt, want)
	}
}
