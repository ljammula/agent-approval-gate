package httpapi

import (
	"net/http"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/ljammula/agent-approval-gate/core/auth"
)

// What one principal may send to /v1: burst requests at once, refilled at perSecond.
const (
	burst     = 60
	perSecond = 10
	// retryAfter is the wait a refused caller is told, in seconds. A refusal costs nothing, so the
	// next request is allowed at most 1/perSecond later; 1 is the smallest whole number that covers it.
	retryAfter = "1"
)

// limiter keeps one token bucket per principal ID, in this process only. Only an authenticated
// principal gets a bucket, so the map is no larger than the number of principals.
type limiter struct {
	now     func() time.Time
	mu      sync.Mutex // guards buckets and the clock reading, not the requests
	buckets map[string]*rate.Limiter
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{now: now, buckets: map[string]*rate.Limiter{}}
}

// allow takes one request from the principal's allowance and says whether there was one. It reads
// the clock under the lock: a bucket that is given an earlier time than its last refills twice.
func (l *limiter) allow(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[id]
	if !ok {
		b = rate.NewLimiter(perSecond, burst)
		l.buckets[id] = b
	}
	return b.AllowN(l.now(), 1)
}

// limit answers 429 for a principal over its allowance, before next sees the request. A request
// without a principal passes: next answers it 401.
func (l *limiter) limit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if by, ok := auth.PrincipalFrom(r.Context()); ok && !l.allow(by.ID) {
			w.Header().Set("Retry-After", retryAfter)
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many requests"})
			return
		}
		next.ServeHTTP(w, r)
	})
}
