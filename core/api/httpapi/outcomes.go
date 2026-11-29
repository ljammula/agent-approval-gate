package httpapi

import (
	"net/http"
	"net/url"

	"github.com/ljammula/agent-approval-gate/core/api/wire"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
)

var outcomeStatuses = map[outcome.Status]bool{
	outcome.StatusPending: true, outcome.StatusMet: true, outcome.StatusMissed: true,
	outcome.StatusUnknown: true, outcome.StatusNoGoal: true,
}

func (s *server) listOutcomes(r *http.Request, _ gate.Principal) (any, error) {
	f, err := outcomeFilter(r.URL.Query())
	if err != nil {
		return nil, err
	}
	list, err := s.Outcomes.List(r.Context(), f)
	if err != nil {
		return nil, err
	}
	return wire.Outcomes(list), nil
}

// getOutcome answers the outcome of one intervention; outcome.ErrNotFound (404) when it has none,
// as an intervention that has not executed.
func (s *server) getOutcome(r *http.Request, _ gate.Principal) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	o, err := s.Outcomes.Get(r.Context(), id)
	if err != nil {
		return nil, err
	}
	return wire.FromOutcome(o), nil
}

// outcomeFilter reads status, kind, subject_kind with subject_id, since (RFC 3339, kept against
// when the action executed) and limit from the query.
func outcomeFilter(q url.Values) (outcome.Filter, error) {
	f := outcome.Filter{Kind: gate.Kind(q.Get("kind")), Status: outcome.Status(q.Get("status"))}
	if f.Status != "" && !outcomeStatuses[f.Status] {
		return f, wire.BadRequest("unknown status %q", f.Status)
	}
	var err error
	if f.Subject, err = parseSubject(q); err != nil {
		return f, err
	}
	if f.Since, err = parseSince(q); err != nil {
		return f, err
	}
	f.Limit, err = parseLimit(q)
	return f, err
}
