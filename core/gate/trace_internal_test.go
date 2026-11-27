package gate

import (
	"errors"
	"fmt"
	"testing"
)

func TestSpanErrorNamesTheSentinelAndNeverTheDetail(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w: subject id must be valid text", ErrInvalid), ErrInvalid.Error()},
		{fmt.Errorf("claim: %w", ErrNotPending), ErrNotPending.Error()},
		{Refused("customer alice@example.com has no balance"), ErrMoveRefused.Error()},
		{errors.New(`pq: duplicate key value (secret-value-123)`), "internal error"},
	}
	for _, c := range cases {
		if got := spanError(c.err); got != c.want {
			t.Errorf("spanError(%q) = %q, want %q", c.err, got, c.want)
		}
	}
}
