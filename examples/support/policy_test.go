package support_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/examples/support"
	"gopkg.in/yaml.v3"
)

const (
	recallFloor = 0.90
	groupFloor  = 0.85
	minQueries  = 30
)

type labelled struct {
	Terms    []string `yaml:"terms"`
	Relevant []string `yaml:"relevant"`
	Group    string   `yaml:"group"`
}

func TestPolicySectionsAreWellFormed(t *testing.T) {
	id := regexp.MustCompile(`^RP-[0-9]{2}$`)
	long := regexp.MustCompile(`\d{9,}`)
	secs := support.Sections()
	if len(secs) != 14 {
		t.Fatalf("sections=%d, want 14", len(secs))
	}
	seen := map[string]bool{}
	for i, s := range secs {
		if !id.MatchString(s.ID) || seen[s.ID] {
			t.Fatalf("bad or repeated id %q", s.ID)
		}
		seen[s.ID] = true
		if want := fmt.Sprintf("RP-%02d", i+1); s.ID != want {
			t.Fatalf("section %d id=%s, want %s", i, s.ID, want)
		}
		if s.Title == "" || s.Text == "" {
			t.Fatalf("%s has an empty title or text", s.ID)
		}
		if n := len([]rune(s.Text)); n > 600 {
			t.Fatalf("%s text is %d runes, over 600", s.ID, n)
		}
		if long.MatchString(s.Title + s.Text) {
			t.Fatalf("%s holds a run of 9 or more digits", s.ID)
		}
	}
}

func sectionText(t *testing.T, id string) string {
	t.Helper()
	for _, s := range support.Sections() {
		if s.ID == id {
			return s.Title + " " + s.Text
		}
	}
	t.Fatalf("no section %s", id)
	return ""
}

func TestPolicyAgreesWithKinds(t *testing.T) {
	days := int(support.RefundWindow / (24 * time.Hour))
	for id, want := range map[string]string{
		"RP-01": fmt.Sprintf("within %d days", days),
		"RP-02": fmt.Sprintf("%d cents", support.AutoRefundLimitCents),
		"RP-03": "damaged_item",
		"RP-04": "wrong_item",
		"RP-05": "not_delivered",
		"RP-06": "changed_mind",
		"RP-07": "Claim code other:",
	} {
		if !strings.Contains(sectionText(t, id), want) {
			t.Errorf("%s does not state %q", id, want)
		}
	}
}

func TestParseSectionsRefusesMalformedFiles(t *testing.T) {
	ok := "# Title\n\n## RP-01 One\nbody one\n\n## RP-02 Two\nbody two\n"
	secs, err := support.ParseSections(ok)
	if err != nil || len(secs) != 2 || secs[1].Text != "body two" {
		t.Fatalf("well-formed file: %v %v", secs, err)
	}
	crlf, err := support.ParseSections(strings.ReplaceAll(ok, "\n", "\r\n"))
	if err != nil || len(crlf) != 2 || crlf[0].Title != "One" || crlf[0].Text != "body one" {
		t.Fatalf("CRLF file: %+v %v", crlf, err)
	}
	for name, md := range map[string]string{
		"bad heading id":       "## RP-1 One\nbody\n",
		"heading without id":   "## Intro\nbody\n",
		"heading no title":     "## RP-01\nbody\n",
		"text before heading":  "stray text\n## RP-01 One\nbody\n",
		"duplicate id":         "## RP-01 One\nbody\n## RP-01 Again\nbody\n",
		"no sections":          "# Title\n",
		"malformed after good": "## RP-01 One\nbody\n## rp-02 Two\nbody\n",
	} {
		if _, err := support.ParseSections(md); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestSearchUnknownTermAndZeroK(t *testing.T) {
	hits := support.Search([]string{"zzz_no_such_term"}, 3)
	if len(hits) != 0 {
		t.Fatalf("hits for an unknown term: %v", hits)
	}
	if got := support.Search([]string{"refund"}, 0); len(got) != 0 {
		t.Fatalf("k=0 returned %d hits", len(got))
	}
}

func TestSearchIsDeterministic(t *testing.T) {
	ids := func() []string {
		var out []string
		for _, h := range support.Search([]string{"refund", "other", "delivered"}, 3) {
			out = append(out, h.ID)
		}
		return out
	}
	first := ids()
	for range 20 {
		if got := ids(); !slices.Equal(got, first) {
			t.Fatalf("ids changed: %v then %v", first, got)
		}
	}
	if len(first) != 3 {
		t.Fatalf("ids=%v, want 3 hits", first)
	}
}

func searchTool(t *testing.T) func(string) (any, error) {
	t.Helper()
	s, c := rig()
	for _, tool := range support.Tools(s, c) {
		if tool.Name == "search_refund_policy" {
			return func(in string) (any, error) {
				return tool.Handle(context.Background(), gate.Principal{ID: support.AgentID, Role: gate.RoleAgent}, json.RawMessage(in))
			}
		}
	}
	t.Fatal("search_refund_policy is not registered")
	return nil
}

func TestSearchPolicyReturnsCorpusTextOnly(t *testing.T) {
	call := searchTool(t)
	corpus := map[string]support.Section{}
	for _, s := range support.Sections() {
		corpus[s.ID] = s
	}
	got, err := call(`{"terms":["damaged_item","refund","delivered"],"k":3}`)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	for _, banned := range []string{"CANARY", "@example.com", "4111"} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("result holds %q: %s", banned, raw)
		}
	}
	var out struct {
		Sections []map[string]string `json:"sections"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Sections) == 0 || len(out.Sections) > 3 {
		t.Fatalf("sections=%d", len(out.Sections))
	}
	for _, s := range out.Sections {
		if len(s) != 3 {
			t.Fatalf("section keys=%v, want id, title, text", s)
		}
		c, ok := corpus[s["id"]]
		if !ok || s["title"] != c.Title || s["text"] != c.Text {
			t.Fatalf("section %v is not corpus text", s)
		}
	}
	if out.Sections[0]["id"] != "RP-03" {
		t.Fatalf("top hit=%s, want RP-03", out.Sections[0]["id"])
	}
}

func TestSearchIgnoresTermsEverySectionHolds(t *testing.T) {
	if hits := support.Search([]string{"refund"}, 3); len(hits) != 0 {
		t.Fatalf("a generic term alone returned %v", hits)
	}
	got, err := searchTool(t)(`{"terms":["refund"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(got); string(raw) != `{"sections":[]}` {
		t.Fatalf("got %s", raw)
	}
	with := support.Search([]string{"refund", "damaged_item"}, 1)
	if len(with) != 1 || with[0].ID != "RP-03" {
		t.Fatalf("hits=%v", with)
	}
}

func TestSearchPolicyNoMatchReturnsEmptyList(t *testing.T) {
	got, err := searchTool(t)(`{"terms":["zzz_no_such_term"]}`)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	if string(raw) != `{"sections":[]}` {
		t.Fatalf("got %s", raw)
	}
}

func TestSearchPolicyValidatesInput(t *testing.T) {
	call := searchTool(t)
	nine := `["a","b","c","d","e","f","g","h","i"]`
	for name, in := range map[string]string{
		"no terms":         `{"terms":[]}`,
		"missing terms":    `{"k":2}`,
		"nine terms":       `{"terms":` + nine + `}`,
		"upper case":       `{"terms":["Refund"]}`,
		"space":            `{"terms":["two words"]}`,
		"punctuation":      `{"terms":["a-b"]}`,
		"empty term":       `{"terms":[""]}`,
		"long term":        `{"terms":["` + strings.Repeat("a", 41) + `"]}`,
		"k zero":           `{"terms":["refund"],"k":0}`,
		"k four":           `{"terms":["refund"],"k":4}`,
		"k not number":     `{"terms":["refund"],"k":"3"}`,
		"unknown field":    `{"terms":["refund"],"extra":1}`,
		"terms not a list": `{"terms":"refund"}`,
		"not json":         `nope`,
	} {
		if _, err := call(in); !errors.Is(err, gate.ErrInvalid) {
			t.Errorf("%s: err=%v, want ErrInvalid", name, err)
		}
	}
	for name, in := range map[string]string{
		"eight terms": `{"terms":["a","b","c","d","e","f","g","h"]}`,
		"k one":       `{"terms":["refund"],"k":1}`,
		"forty runes": `{"terms":["` + strings.Repeat("a", 40) + `"]}`,
	} {
		if _, err := call(in); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPolicyRecallAt3(t *testing.T) {
	raw, err := os.ReadFile("policy/queries.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var qs []labelled
	if err := yaml.Unmarshal(raw, &qs); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, s := range support.Sections() {
		ids[s.ID] = true
	}
	sum, count := map[string]float64{}, map[string]int{}
	for _, q := range qs {
		if len(q.Terms) == 0 || len(q.Relevant) == 0 || (q.Group != "agent" && q.Group != "phrase") {
			t.Fatalf("bad query %+v", q)
		}
		for _, id := range q.Relevant {
			if !ids[id] {
				t.Fatalf("query %v labels unknown section %s", q.Terms, id)
			}
		}
		var top []string
		for _, h := range support.Search(q.Terms, 3) {
			top = append(top, h.ID)
		}
		found := 0
		for _, id := range q.Relevant {
			if slices.Contains(top, id) {
				found++
			}
		}
		r := float64(found) / float64(len(q.Relevant))
		if r < 1 {
			t.Logf("miss %v group=%s relevant=%v top3=%v", q.Terms, q.Group, q.Relevant, top)
		}
		sum[q.Group] += r
		sum["all"] += r
		count[q.Group]++
		count["all"]++
	}
	for _, g := range []string{"agent", "phrase", "all"} {
		t.Logf("recall@3 %s: %.3f over %d queries", g, sum[g]/float64(max(count[g], 1)), count[g])
	}
	if count["all"] < minQueries {
		t.Fatalf("%d queries, want at least %d", count["all"], minQueries)
	}
	if count["phrase"] < 12 {
		t.Fatalf("%d phrase queries, want at least 12", count["phrase"])
	}
	if got := sum["all"] / float64(count["all"]); got < recallFloor {
		t.Fatalf("recall@3 %.3f is under %.2f", got, recallFloor)
	}
	for _, g := range []string{"agent", "phrase"} {
		if got := sum[g] / float64(count[g]); got < groupFloor {
			t.Fatalf("recall@3 of group %s %.3f is under %.2f", g, got, groupFloor)
		}
	}
}
