package gate

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var subjectKindPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Storable: valid UTF-8 without a NUL byte, which a text column can hold.
func Storable(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }

// ValidKind says whether s can be the kind of a proposal or task: 1 to MaxKindLen bytes of
// storable text that matches the kind pattern.
func ValidKind(s string) bool {
	return s != "" && len(s) <= MaxKindLen && Storable(s) && subjectKindPattern.MatchString(s)
}

// ValidSubjectKind says whether s can be a subject's kind: 1 to MaxSubjectKindLen bytes that
// match the kind pattern.
func ValidSubjectKind(s string) bool {
	return s != "" && len(s) <= MaxSubjectKindLen && subjectKindPattern.MatchString(s)
}

// ValidSubjectID says whether s can be a subject's ID: 1 to MaxSubjectIDLen bytes of storable text.
func ValidSubjectID(s string) bool {
	return s != "" && len(s) <= MaxSubjectIDLen && Storable(s)
}

// Scrub makes s storable: invalid bytes become U+FFFD and NUL bytes go.
func Scrub(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\x00", "")
}

// Cut keeps the first n runes of s.
func Cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// validShape rejects a proposal that cannot even be stored as a denied row.
func validShape(p Proposal) error {
	switch {
	case !ValidKind(string(p.Kind)):
		return invalid("kind must match %s and be at most %d characters", subjectKindPattern, MaxKindLen)
	case !ValidSubjectKind(p.Subject.Kind):
		return invalid("subject kind must match %s and be at most %d characters", subjectKindPattern, MaxSubjectKindLen)
	case !ValidSubjectID(p.Subject.ID):
		return invalid("subject id must be valid text of 1 to %d bytes", MaxSubjectIDLen)
	case p.ClientKey == "" || len(p.ClientKey) > MaxClientKeyLen || !Storable(p.ClientKey):
		return invalid("client key must be valid text of 1 to %d bytes", MaxClientKeyLen)
	}
	return nil
}

// bounds says why the proposal's reason, evidence, expectations or arguments are out of bounds, or "".
func bounds(p Proposal) string {
	if why := reasonBounds(p.Reason); why != "" {
		return why
	}
	if why := evidenceBounds(p.Evidence); why != "" {
		return why
	}
	if why := expectBounds(p.Expect); why != "" {
		return why
	}
	return argsBounds(p.Args)
}

func reasonBounds(reason string) string {
	switch {
	case !Storable(reason):
		return "reason must be valid text without NUL bytes"
	case strings.TrimSpace(reason) == "" || utf8.RuneCountInString(reason) > MaxReasonLen:
		return fmt.Sprintf("reason must be 1 to %d characters", MaxReasonLen)
	}
	return ""
}

func evidenceBounds(evidence []string) string {
	if len(evidence) < 1 || len(evidence) > MaxEvidence {
		return fmt.Sprintf("evidence must have 1 to %d items", MaxEvidence)
	}
	for _, e := range evidence {
		switch {
		case !Storable(e):
			return "evidence must be valid text without NUL bytes"
		case strings.TrimSpace(e) == "" || utf8.RuneCountInString(e) > MaxEvidenceLen:
			return fmt.Sprintf("each evidence item must be 1 to %d characters", MaxEvidenceLen)
		}
	}
	return ""
}

func expectBounds(expect map[string]string) string {
	if len(expect) < 1 || len(expect) > MaxExpectKeys {
		return fmt.Sprintf("expect must have 1 to %d keys", MaxExpectKeys)
	}
	for k, v := range expect {
		switch {
		case !Storable(k) || !Storable(v):
			return "expect must be valid text without NUL bytes"
		case k == "" || utf8.RuneCountInString(k) > MaxExpectKeyLen:
			return fmt.Sprintf("each expect key must be 1 to %d characters", MaxExpectKeyLen)
		case utf8.RuneCountInString(v) > MaxExpectValueLen:
			return fmt.Sprintf("each expect value must be at most %d characters", MaxExpectValueLen)
		}
	}
	return ""
}

func argsBounds(args map[string]any) string {
	if len(args) > MaxArgsKeys {
		return fmt.Sprintf("args must have at most %d keys", MaxArgsKeys)
	}
	if !textValue(args) {
		return "args must be valid text without NUL bytes"
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return "args must be encodable as JSON"
	}
	if len(raw) > MaxArgsBytes {
		return fmt.Sprintf("args must encode to at most %d bytes", MaxArgsBytes)
	}
	return ""
}

// textValue says whether every string in v (and every map key) is storable.
func textValue(v any) bool {
	switch x := v.(type) {
	case string:
		return Storable(x)
	case []string:
		return !slices.ContainsFunc(x, func(s string) bool { return !Storable(s) })
	case []any:
		return !slices.ContainsFunc(x, func(e any) bool { return !textValue(e) })
	case map[string]string:
		for k, s := range x {
			if !Storable(k) || !Storable(s) {
				return false
			}
		}
	case map[string]any:
		for k, e := range x {
			if !Storable(k) || !textValue(e) {
				return false
			}
		}
	}
	return true
}

// scrubbedReason, scrubbedEvidence and scrubbedExpect make what a denied row keeps storable and
// within the limits.
func scrubbedReason(reason string) string { return Cut(Scrub(reason), MaxReasonLen) }

func scrubbedEvidence(evidence []string) []string {
	out := make([]string, 0, min(len(evidence), MaxEvidence))
	for _, e := range evidence[:min(len(evidence), MaxEvidence)] {
		out = append(out, Cut(Scrub(e), MaxEvidenceLen))
	}
	return out
}

func scrubbedExpect(expect map[string]string) map[string]string {
	out := map[string]string{}
	keys := slices.Sorted(maps.Keys(expect))
	for _, k := range keys[:min(len(keys), MaxExpectKeys)] {
		out[Cut(Scrub(k), MaxExpectKeyLen)] = Cut(Scrub(expect[k]), MaxExpectValueLen)
	}
	return out
}

// mismatch says how what Current read differs from what the proposer expected, or "". The keys
// are compared sorted, and the first that differs or is missing decides.
func mismatch(want map[string]string, got Observed) string {
	for _, k := range slices.Sorted(maps.Keys(want)) {
		have, ok := got[k]
		switch {
		case !ok:
			return fmt.Sprintf("%s: expected %q, found nothing", k, want[k])
		case have != want[k]:
			return fmt.Sprintf("%s: expected %q, found %q", k, want[k], have)
		}
	}
	return ""
}
