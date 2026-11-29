package auth

import (
	"net/http"
	"slices"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// Require wraps a handler so that only an authenticated request reaches it, with the principal in
// its context. Any other request gets 401 and the handler never runs.
func Require(a Authenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, err := a.Authenticate(r)
			if err != nil || p.ID == "" {
				WriteUnauthorized(w)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
		})
	}
}

// WriteUnauthorized answers 401 with a JSON body and a Bearer challenge. Every endpoint that
// refuses a request for lack of a principal uses it, so the answer is the same everywhere.
func WriteUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="aag"`)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":"unauthenticated"}` + "\n"))
}

// AllowRoles wraps a handler so that only a principal with one of the given roles reaches it;
// any other role, a role this code does not know included, gets 403. It is an allow-list on
// purpose: a new role reaches nothing until a route names it. Put it inside Require: a request
// without a principal is that middleware's 401.
func AllowRoles(roles ...gate.Role) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if p, ok := PrincipalFrom(r.Context()); ok && slices.Contains(roles, p.Role) {
				next.ServeHTTP(w, r)
				return
			}
			WriteForbidden(w)
		})
	}
}

// WriteForbidden answers 403 with a JSON body.
func WriteForbidden(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(`{"error":"forbidden"}` + "\n"))
}
