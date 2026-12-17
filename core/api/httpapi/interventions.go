package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/api/wire"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

func (s *server) listInterventions(r *http.Request, _ gate.Principal) (any, error) {
	f, err := interventionFilter(r.URL.Query())
	if err != nil {
		return nil, err
	}
	ivs, err := s.Gate.List(r.Context(), f)
	if err != nil {
		return nil, err
	}
	return wire.Interventions(ivs), nil
}

func (s *server) getIntervention(r *http.Request, _ gate.Principal) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	iv, err := s.Gate.Get(r.Context(), id)
	if err != nil {
		return nil, err
	}
	return wire.FromIntervention(iv), nil
}

func (s *server) approve(r *http.Request, by gate.Principal) (any, error) {
	return s.decide(r, by, s.Gate.Approve)
}

func (s *server) reject(r *http.Request, by gate.Principal) (any, error) {
	return s.decide(r, by, s.Gate.Reject)
}

// decision is the gate's approve or reject.
type decision func(ctx context.Context, id uuid.UUID, by gate.Principal, note string) (gate.Intervention, error)

// decide runs a decision (approve or reject) with the body's note.
func (s *server) decide(r *http.Request, by gate.Principal, decide decision) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	note, err := readNote(r)
	if err != nil {
		return nil, err
	}
	iv, err := decide(r.Context(), id, by, note)
	if err != nil {
		return nil, err
	}
	return wire.FromIntervention(iv), nil
}

var statuses = map[gate.Status]bool{
	gate.StatusPending: true, gate.StatusExecuted: true, gate.StatusRefused: true, gate.StatusRejected: true,
	gate.StatusExpired: true, gate.StatusDenied: true, gate.StatusFailed: true,
}

// interventionFilter reads status, kind, subject_kind with subject_id, proposed_by, since
// (RFC 3339), before (exclusive intervention UUID) and limit from the query.
func interventionFilter(q url.Values) (gate.Filter, error) {
	f := gate.Filter{Kind: gate.Kind(q.Get("kind")), ProposedBy: q.Get("proposed_by"), Status: gate.Status(q.Get("status"))}
	if f.Status != "" && !statuses[f.Status] {
		return f, wire.BadRequest("unknown status %q", f.Status)
	}
	var err error
	if f.Subject, err = parseSubject(q); err != nil {
		return f, err
	}
	if f.Since, err = parseSince(q); err != nil {
		return f, err
	}
	if f.Before, err = parseBefore(q); err != nil {
		return f, err
	}
	f.Limit, err = parseLimit(q)
	return f, err
}

func parseBefore(q url.Values) (*uuid.UUID, error) {
	if !q.Has("before") {
		return nil, nil
	}
	id, err := uuid.Parse(q.Get("before"))
	if err != nil {
		return nil, wire.BadRequest("before is not a UUID")
	}
	return &id, nil
}

// parseSubject reads subject_kind with subject_id; nil when the query has neither.
func parseSubject(q url.Values) (*gate.Subject, error) {
	if q.Has("subject_kind") != q.Has("subject_id") {
		return nil, wire.BadRequest("subject_kind and subject_id go together")
	}
	if !q.Has("subject_kind") {
		return nil, nil
	}
	return &gate.Subject{Kind: q.Get("subject_kind"), ID: q.Get("subject_id")}, nil
}

// parseSince reads since as an RFC 3339 time; the zero time when absent.
func parseSince(q url.Values) (time.Time, error) {
	v := q.Get("since")
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, wire.BadRequest("since is not an RFC 3339 time")
	}
	return t, nil
}

// parseUntil reads until as an RFC 3339 time; the zero time when absent.
func parseUntil(q url.Values) (time.Time, error) {
	v := q.Get("until")
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, wire.BadRequest("until is not an RFC 3339 time")
	}
	return t, nil
}

// parseLimit reads limit from the query; absent is 0, which the gate turns into its maximum.
func parseLimit(q url.Values) (int, error) {
	v := q.Get("limit")
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, wire.BadRequest("limit is not a number")
	}
	return n, nil
}
