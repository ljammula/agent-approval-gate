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

// RoleOutside is a caller from outside the organisation, such as another party's agent. It may
// use the inbox endpoint and nothing else: the gate has no use for it, so core/gate does not know
// the role, and the app refuses it on every other route.
const RoleOutside gate.Role = "outside"
