package httpapi

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/api/wire"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/report"
)

func (s *server) listReports(r *http.Request, _ gate.Principal) (any, error) {
	q := r.URL.Query()
	f := report.Filter{Agent: q.Get("agent")}
	if v := q.Get("acked"); v != "" {
		acked, err := strconv.ParseBool(v)
		if err != nil {
			return nil, wire.BadRequest("acked is not true or false")
		}
		f.Acked = &acked
	}
	before, err := parseReportBefore(r.URL.RawQuery, q)
	if err != nil {
		return nil, err
	}
	f.Before = before
	limit, err := parseLimit(q)
	if err != nil {
		return nil, err
	}
	f.Limit = limit
	rs, err := s.Reports.List(r.Context(), f)
	if err != nil {
		return nil, err
	}
	return wire.Reports(rs), nil
}

// parseReportBefore is parseBefore, but it also refuses the malformed values that one lets through:
// a pair url.URL.Query drops, and a UUID between two characters that are not braces.
func parseReportBefore(rawQuery string, q url.Values) (*uuid.UUID, error) {
	if beforeDropped(rawQuery) || (q.Has("before") && uuid.Validate(q.Get("before")) != nil) {
		return nil, wire.BadRequest("before is not a UUID")
	}
	return parseBefore(q)
}

// beforeDropped reports whether rawQuery has a before pair that url.URL.Query leaves out: one with
// a bad escape or a semicolon.
func beforeDropped(rawQuery string) bool {
	for pair := range strings.SplitSeq(rawQuery, "&") {
		rawName, _, _ := strings.Cut(pair, "=")
		name, err := url.QueryUnescape(rawName)
		if err != nil || name != "before" {
			continue
		}
		if _, err := url.ParseQuery(pair); err != nil {
			return true
		}
	}
	return false
}

func (s *server) getReport(r *http.Request, _ gate.Principal) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	rep, err := s.Reports.Get(r.Context(), id)
	if err != nil {
		return nil, err
	}
	return wire.FromReport(rep), nil
}

func (s *server) ack(r *http.Request, by gate.Principal) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	note, err := readNote(r)
	if err != nil {
		return nil, err
	}
	rep, err := s.Reports.Ack(r.Context(), by, id, note)
	if err != nil {
		return nil, err
	}
	return wire.FromReport(rep), nil
}
