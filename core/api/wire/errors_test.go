package wire_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/ljammula/agent-approval-gate/core/api/wire"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
	"github.com/ljammula/agent-approval-gate/core/router"
)

func TestRouterErrorsTheTableAddsKeepTheirStatus(t *testing.T) {
	cases := []struct {
		err    error
		status int
		text   string
	}{
		{outcome.ErrNotFound, 404, "outcome not found"},
		{router.ErrAlreadyFinished, 409, "task already finished"},
		{router.ErrBadOutcome, 400, "outcome must be proposed, waited, escalated, reported or failed"},
		{router.ErrNoteTooLong, 400, "note is longer than 1000 characters"},
		{router.ErrUnknownAgent, 403, "unknown agent"},
		{wire.BadRequest("limit is not a number"), 400, "bad request: limit is not a number"},
		{fmt.Errorf("store: %w", gate.ErrExpired), 409, "intervention expired"},
		{errors.New("pq: boom"), 500, "internal"},
		{nil, 500, "internal"},
	}
	for _, c := range cases {
		if got := wire.Status(c.err); got != c.status {
			t.Errorf("Status(%v) = %d, want %d", c.err, got, c.status)
		}
		if got := wire.Message(c.err); got != c.text {
			t.Errorf("Message(%v) = %q, want %q", c.err, got, c.text)
		}
	}
	if wire.Known(errors.New("pq: boom")) || !wire.Known(gate.ErrNotFound) {
		t.Error("Known is wrong for an unlisted or a listed error")
	}
}
