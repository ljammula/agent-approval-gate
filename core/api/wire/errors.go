// Package wire is what the HTTP and MCP surfaces share: how an error becomes a status and a
// message, and the JSON shape of an intervention, a report and a task.
package wire

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
	"github.com/ljammula/agent-approval-gate/core/report"
	"github.com/ljammula/agent-approval-gate/core/router"
)

// ErrBadRequest: the request is not well formed (bad JSON, too large, a bad id or query).
var ErrBadRequest = errors.New("bad request")

// ErrPersonOnly: the route is for a person principal; an agent is refused.
var ErrPersonOnly = errors.New("this route is for a person")

// BadRequest says what is wrong with a request; Status is 400.
func BadRequest(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadRequest, fmt.Sprintf(format, args...))
}

// InternalMessage is all a caller learns of an error the table does not list.
const InternalMessage = "internal"

// rule maps the errors it lists to a status. detail keeps the wrapped text, which says what is
// wrong with the input; the others show only the sentinel's own text.
type rule struct {
	status int
	detail bool
	errs   []error
}

// rules is the one table from error to status. The first rule that lists an error wins.
var rules = []rule{
	{http.StatusUnauthorized, false, []error{auth.ErrUnauthenticated, gate.ErrNoPrincipal}},
	{http.StatusForbidden, false, []error{
		gate.ErrAgentDecider, ErrPersonOnly, gate.ErrSelfApproval, gate.ErrNotAgent, router.ErrNotThisAgent, router.ErrUnknownAgent,
	}},
	{http.StatusNotFound, false, []error{gate.ErrNotFound, report.ErrReportNotFound, router.ErrTaskNotFound, outcome.ErrNotFound}},
	{http.StatusConflict, false, []error{
		gate.ErrNotPending, gate.ErrExpired, report.ErrAlreadyAcked, router.ErrAlreadyFinished,
	}},
	{http.StatusBadRequest, true, []error{gate.ErrInvalid, ErrBadRequest}},
	{http.StatusBadRequest, false, []error{gate.ErrUnknownBefore, gate.ErrNoteRequired, router.ErrBadOutcome, router.ErrNoteTooLong}},
}

func match(err error) (rule, error, bool) {
	for _, r := range rules {
		for _, e := range r.errs {
			if errors.Is(err, e) {
				return r, e, true
			}
		}
	}
	return rule{}, nil, false
}

// Status is the HTTP status for err: 500 for an error the table does not list.
func Status(err error) int {
	if r, _, ok := match(err); ok {
		return r.status
	}
	return http.StatusInternalServerError
}

// Message is the text a caller may see for err: the table's error text, or InternalMessage.
func Message(err error) string {
	r, sentinel, ok := match(err)
	switch {
	case !ok:
		return InternalMessage
	case r.detail:
		return err.Error()
	}
	return sentinel.Error()
}

// Known says whether the table lists err, so that it is safe to show and need not be logged.
func Known(err error) bool {
	_, _, ok := match(err)
	return ok
}
