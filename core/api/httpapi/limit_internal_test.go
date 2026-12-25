package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

// It reads a private field: what the limiter keeps in memory has no effect visible from outside.
func TestTheLimiterKeepsOneBucketPerPrincipalAndNoneForARequestWithoutOne(t *testing.T) {
	l := newLimiter(time.Now)
	h := l.limit(http.NotFoundHandler())
	for i := range 300 {
		req := httptest.NewRequest("GET", "/v1/me", nil)
		h.ServeHTTP(httptest.NewRecorder(), req)
		by := gate.Principal{ID: []string{"a1", "p1", "p2"}[i%3], Role: gate.RolePerson}
		h.ServeHTTP(httptest.NewRecorder(), req.WithContext(auth.WithPrincipal(req.Context(), by)))
	}
	if len(l.buckets) != 3 {
		t.Errorf("%d buckets after requests from 3 principals, want 3", len(l.buckets))
	}
}
