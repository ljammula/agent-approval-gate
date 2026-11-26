package auth

import (
	"context"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

type principalKey struct{}

// WithPrincipal returns a context that carries p.
func WithPrincipal(ctx context.Context, p gate.Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the principal the middleware put in ctx.
func PrincipalFrom(ctx context.Context) (gate.Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(gate.Principal)
	return p, ok
}
