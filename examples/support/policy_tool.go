package support

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

const (
	// MaxSearchTerms is the most terms one policy search takes.
	MaxSearchTerms = 8
	// MaxSearchHits is the most sections one policy search returns.
	MaxSearchHits = 3
)

var searchTerm = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)

func searchSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"terms": map[string]any{"type": "array", "items": map[string]any{"type": "string", "pattern": searchTerm.String()}, "minItems": 1, "maxItems": MaxSearchTerms},
		"k":     map[string]any{"type": "integer", "minimum": 1, "maximum": MaxSearchHits},
	}, "required": []string{"terms"}, "additionalProperties": false}
}

// parseSearch checks the input: 1 to MaxSearchTerms coded terms and k from 1 to MaxSearchHits (default MaxSearchHits).
func parseSearch(raw json.RawMessage) ([]string, int, error) {
	var in struct {
		Terms []string `json:"terms"`
		K     *int     `json:"k"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, 0, fmt.Errorf("%w: %v", gate.ErrInvalid, err)
	}
	if len(in.Terms) < 1 || len(in.Terms) > MaxSearchTerms {
		return nil, 0, fmt.Errorf("%w: terms must hold 1 to %d entries", gate.ErrInvalid, MaxSearchTerms)
	}
	for _, t := range in.Terms {
		if !searchTerm.MatchString(t) {
			return nil, 0, fmt.Errorf("%w: a term must match %s", gate.ErrInvalid, searchTerm)
		}
	}
	k := MaxSearchHits
	if in.K != nil {
		k = *in.K
	}
	if k < 1 || k > MaxSearchHits {
		return nil, 0, fmt.Errorf("%w: k must be from 1 to %d", gate.ErrInvalid, MaxSearchHits)
	}
	return in.Terms, k, nil
}

// searchRefundPolicy returns the refund policy sections that best match coded terms. The corpus is
// fixed text shipped with the binary, so the result holds no ticket data; the agent still treats it as untrusted.
func searchRefundPolicy() mcpapi.Tool {
	return mcpapi.Tool{Name: "search_refund_policy", Description: "Search the refund policy with coded terms. Returns the best matching sections.", InputSchema: searchSchema(), Handle: func(_ context.Context, _ gate.Principal, raw json.RawMessage) (any, error) {
		terms, k, err := parseSearch(raw)
		if err != nil {
			return nil, err
		}
		out := []map[string]string{}
		for _, h := range Search(terms, k) {
			out = append(out, map[string]string{"id": h.ID, "title": h.Title, "text": h.Text})
		}
		return map[string]any{"sections": out}, nil
	}}
}
