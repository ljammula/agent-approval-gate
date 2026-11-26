// Package auth says who a request is. The caller's credentials set the principal, never the
// request body; the gate then decides what that principal may do.
package auth

import (
	"errors"
	"net/http"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// ErrUnauthenticated: the request carries no credential, or one that is not known.
var ErrUnauthenticated = errors.New("unauthenticated")

// Authenticator turns a request into the principal that made it.
type Authenticator interface {
	// Authenticate returns the principal, or ErrUnauthenticated.
	Authenticate(r *http.Request) (gate.Principal, error)
}
