package support

import (
	"bufio"
	_ "embed"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
)

//go:embed policy/refund_policy.md
var policyMarkdown string

// Section is one numbered rule of the refund policy.
type Section struct{ ID, Title, Text string }

// Hit is a section a search found, with its BM25 score.
type Hit struct {
	Section
	Score float64
}

const (
	bm25K1 = 1.2
	bm25B  = 0.75
)

var (
	headingLine  = regexp.MustCompile(`^## (RP-[0-9]{2}) (.+)$`)
	policyToken  = regexp.MustCompile(`[a-z0-9_]+`)
	loadedPolicy = sync.OnceValue(buildPolicy)
)

type policyIndex struct {
	sections []Section
	tf       []map[string]int
	length   []int
	df       map[string]int
	avgLen   float64
}

// Sections returns the policy sections in file order.
func Sections() []Section {
	return append([]Section(nil), loadedPolicy().sections...)
}

// PolicyCitePrefix starts an evidence item that cites a policy section: "policy:RP-03".
const PolicyCitePrefix = "policy:"

// HasSection says whether id names a section of the policy.
func HasSection(id string) bool {
	for _, s := range loadedPolicy().sections {
		if s.ID == id {
			return true
		}
	}
	return false
}

func buildPolicy() *policyIndex {
	secs, err := parseSections(policyMarkdown)
	if err != nil {
		panic(err) // the file is embedded; TestPolicySectionsAreWellFormed keeps it valid
	}
	ix := &policyIndex{sections: secs, df: map[string]int{}}
	total := 0
	for _, s := range secs {
		tf := map[string]int{}
		toks := tokens(s.Title + " " + s.Text)
		for _, tok := range toks {
			tf[tok]++
		}
		for tok := range tf {
			ix.df[tok]++
		}
		ix.tf = append(ix.tf, tf)
		ix.length = append(ix.length, len(toks))
		total += len(toks)
	}
	ix.avgLen = float64(total) / float64(len(secs))
	return ix
}

func tokens(s string) []string { return policyToken.FindAllString(strings.ToLower(s), -1) }

// parseSections reads "## RP-nn title" headings; the lines under one form its text. It refuses
// text before the first heading, a "## " line that is not a well-formed heading, and a repeated id.
func parseSections(md string) ([]Section, error) {
	var out []Section
	var body []string
	seen := map[string]bool{}
	flush := func() {
		if len(out) > 0 {
			out[len(out)-1].Text = strings.TrimSpace(strings.Join(body, " "))
		}
		body = nil
	}
	sc := bufio.NewScanner(strings.NewReader(md))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimRight(sc.Text(), " \r")
		switch m := headingLine.FindStringSubmatch(line); {
		case m != nil:
			if seen[m[1]] {
				return nil, fmt.Errorf("refund policy line %d: repeated id %s", n, m[1])
			}
			seen[m[1]] = true
			flush()
			out = append(out, Section{ID: m[1], Title: m[2]})
		case strings.HasPrefix(line, "## "):
			return nil, fmt.Errorf("refund policy line %d: malformed section heading", n)
		case len(out) > 0 && line != "":
			body = append(body, line)
		case len(out) == 0 && line != "" && !strings.HasPrefix(line, "# "):
			return nil, fmt.Errorf("refund policy line %d: text before the first section", n)
		}
	}
	flush()
	if len(out) == 0 {
		return nil, fmt.Errorf("refund policy has no sections")
	}
	return out, sc.Err()
}

// score is the BM25 score of section i for the distinct terms.
func (ix *policyIndex) score(i int, terms []string) float64 {
	n := float64(len(ix.sections))
	total := 0.0
	for _, t := range terms {
		f := float64(ix.tf[i][t])
		df := float64(ix.df[t])
		if f == 0 || df == n { // a term every section holds tells them apart not at all
			continue
		}
		idf := math.Log(1 + (n-df+0.5)/(df+0.5))
		total += idf * f * (bm25K1 + 1) / (f + bm25K1*(1-bm25B+bm25B*float64(ix.length[i])/ix.avgLen))
	}
	return total
}

// Search ranks sections against terms with BM25 and returns at most k with a positive score. Equal
// scores are ordered by section id, so the same terms always give the same hits.
func Search(terms []string, k int) []Hit {
	ix := loadedPolicy()
	seen := map[string]bool{}
	var distinct []string
	for _, t := range terms {
		if t = strings.ToLower(t); !seen[t] {
			seen[t] = true
			distinct = append(distinct, t)
		}
	}
	var hits []Hit
	for i, s := range ix.sections {
		if sc := ix.score(i, distinct); sc > 0 {
			hits = append(hits, Hit{Section: s, Score: sc})
		}
	}
	sort.SliceStable(hits, func(a, b int) bool {
		if hits[a].Score != hits[b].Score {
			return hits[a].Score > hits[b].Score
		}
		return hits[a].ID < hits[b].ID
	})
	if k >= 0 && len(hits) > k {
		hits = hits[:k]
	}
	return hits
}
