package httpapi

import (
	"net/http"
	"strconv"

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
	before, err := parseBefore(q)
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
