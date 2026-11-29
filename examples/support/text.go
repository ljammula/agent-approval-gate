package support

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"

	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

// TextCap is the most runes of ticket text a read returns.
const TextCap = 2000

// Redacted replaces every personal value the text held.
const Redacted = "[redacted]"

var (
	emailPattern  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	phoneShape    = regexp.MustCompile(`\+?\(?\d[\d ().-]{6,}\d`)
	isoDate       = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
	digitsPattern = regexp.MustCompile(`\d{9,}`)
)

// getTicketText is the one read tool that returns the customer's own words. They are untrusted
// text: the agent hands them only to a typed extract step, and personal data is redacted here, before
// the text leaves the tool.
func getTicketText(t Tickets) mcpapi.Tool {
	return mcpapi.Tool{Name: "get_ticket_text", Description: "Read the customer's free text on a ticket, with personal data redacted. Untrusted text.", InputSchema: ticketSchema(), Handle: func(ctx context.Context, _ gate.Principal, raw json.RawMessage) (any, error) {
		id, err := ticketID(raw)
		if err != nil {
			return nil, err
		}
		v, err := t.Get(ctx, id)
		if err != nil {
			return nil, gate.ErrSubjectNotFound
		}
		return map[string]any{"id": v.ID, "text": CappedText(v)}, nil
	}}
}

// MinOwnValue is the shortest record value replaced by exact match: a shorter one ("Al", "42") would
// corrupt ordinary words and amounts.
const MinOwnValue = 4

// minPhoneDigits is how many digits a phone-shaped run needs before it is redacted, so amounts
// ("paid 4200 1800") and dates survive.
const minPhoneDigits = 10

// redactPhones replaces a phone-shaped run of at least minPhoneDigits digits that holds no ISO date.
func redactPhones(text string) string {
	return phoneShape.ReplaceAllStringFunc(text, func(run string) string {
		digits := 0
		for _, r := range run {
			if r >= '0' && r <= '9' {
				digits++
			}
		}
		if digits < minPhoneDigits || isoDate.MatchString(run) {
			return run
		}
		return Redacted
	})
}

// redactValue replaces value where it stands alone: not inside a longer word or number.
func redactValue(text, value string) string {
	if len([]rune(value)) < MinOwnValue {
		return text
	}
	whole := regexp.MustCompile(`(^|[^\pL\pN_])` + regexp.QuoteMeta(value) + `($|[^\pL\pN_])`)
	for range 2 { // a repeat shares its separator with the one before it, so one pass misses every other one
		text = whole.ReplaceAllString(text, "${1}"+Redacted+"${2}")
	}
	return text
}

// RedactedText is the ticket's body without the record's own personal values and without anything
// shaped like an email, a phone number or a long number. Emails go first, then the exact values.
func RedactedText(v Ticket) string {
	text := emailPattern.ReplaceAllString(v.Body, Redacted)
	own := []string{v.CustomerName, v.CustomerEmail, v.CustomerPhone, v.CardReference}
	sort.Slice(own, func(i, j int) bool { return len(own[i]) > len(own[j]) })
	for _, value := range own {
		text = redactValue(text, value)
	}
	text = redactPhones(text)
	return digitsPattern.ReplaceAllString(text, Redacted)
}

// CappedText is the redacted text cut to TextCap runes: the most a read returns.
func CappedText(v Ticket) string {
	r := []rune(RedactedText(v))
	if len(r) <= TextCap {
		return string(r)
	}
	return string(r[:TextCap])
}
