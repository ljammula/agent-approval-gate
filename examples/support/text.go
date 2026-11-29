package support

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

// TextCap is the most runes of ticket text a read returns.
const TextCap = 2000

// Redacted replaces every personal value the text held.
const Redacted = "[redacted]"

var (
	emailPattern  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	phonePattern  = regexp.MustCompile(`\+?\d[\d ().-]{7,}\d`)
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

// RedactedText is the ticket's body without the record's own personal values and without anything
// shaped like an email, a phone number or a long number. Emails go first, then the exact values.
func RedactedText(v Ticket) string {
	text := emailPattern.ReplaceAllString(v.Body, Redacted)
	own := []string{v.CustomerName, v.CustomerEmail, v.CustomerPhone, v.CardReference}
	sort.Slice(own, func(i, j int) bool { return len(own[i]) > len(own[j]) })
	for _, value := range own {
		if value != "" {
			text = strings.ReplaceAll(text, value, Redacted)
		}
	}
	text = phonePattern.ReplaceAllString(text, Redacted)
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
