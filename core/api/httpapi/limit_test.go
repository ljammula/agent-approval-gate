package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/api/apitest"
	"github.com/ljammula/agent-approval-gate/core/api/httpapi"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

// allowance is the burst one principal may send.
const allowance = 60

// limited is one API handler for a whole test, on the rig's clock; call builds a new one, with
// full allowances, for each request.
func limited(r *apitest.Rig, a auth.Authenticator, d httpapi.Deps) http.Handler {
	d.Now = r.Clock.Now
	return auth.Require(a)(httpapi.New(d))
}

func send(h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(`{"note":"go"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// served sends n requests and counts the ones that are not refused with 429.
func served(h http.Handler, token string, n int) int {
	count := 0
	for range n {
		if send(h, "GET", "/v1/me", token).Code != http.StatusTooManyRequests {
			count++
		}
	}
	return count
}

func TestAPrincipalHasABurstOf60AcrossRoutesRefilledAt10ASecond(t *testing.T) {
	r := apitest.NewRig(t)
	h := limited(r, r.Tokens, rigDeps(r))
	routes := []struct {
		method, path string
		want         int
	}{
		{"GET", "/v1/me", 200}, {"GET", "/v1/interventions", 200}, {"GET", "/v1/reports", 200},
		{"GET", "/v1/outcomes", 200}, {"GET", "/v1/nowhere", 404}, {"DELETE", "/v1/me", 405},
	}
	for i := range allowance {
		rt := routes[i%len(routes)]
		if rec := send(h, rt.method, rt.path, apitest.PersonToken); rec.Code != rt.want {
			t.Fatalf("request %d, %s %s = %d, want %d", i+1, rt.method, rt.path, rec.Code, rt.want)
		}
	}
	for _, rt := range routes {
		if rec := send(h, rt.method, rt.path, apitest.PersonToken); rec.Code != http.StatusTooManyRequests {
			t.Errorf("%s %s past the burst = %d, want 429", rt.method, rt.path, rec.Code)
		}
	}
	for _, c := range []struct {
		wait time.Duration
		want int
	}{{time.Second, 10}, {time.Hour, allowance}} {
		r.Clock.Advance(c.wait)
		if got := served(h, apitest.PersonToken, 2*allowance); got != c.want {
			t.Errorf("served %d after %v, want %d", got, c.wait, c.want)
		}
	}
}

// oneOwner authenticates every bearer token as the same principal.
type oneOwner struct{}

func (oneOwner) Authenticate(*http.Request) (gate.Principal, error) { return apitest.Person, nil }

func TestAllTokensOfAPrincipalShareOneAllowance(t *testing.T) {
	r := apitest.NewRig(t)
	h := limited(r, oneOwner{}, rigDeps(r))
	if got := served(h, "laptop", 40) + served(h, "phone", 40); got != allowance {
		t.Errorf("two tokens of one principal were served %d requests, want %d", got, allowance)
	}
}

func TestAnApprovePastTheLimitChangesNothingAndRunsAfterRetryAfter(t *testing.T) {
	r := apitest.NewRig(t)
	h := limited(r, r.Tokens, rigDeps(r))
	iv := r.Propose(t, "k1")
	approve := "/v1/interventions/" + iv.ID.String() + "/approve"
	served(h, apitest.PersonToken, allowance)

	rec := send(h, "POST", approve, apitest.PersonToken)
	if rec.Code != http.StatusTooManyRequests || strings.TrimSpace(rec.Body.String()) != `{"error":"too many requests"}` ||
		rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("approve past the limit = %d %q %v, want 429 as JSON", rec.Code, rec.Body, rec.Header())
	}
	stored, err := r.Gate.Get(context.Background(), iv.ID)
	if err != nil || stored.Status != gate.StatusPending || r.Kind.State() != "on" {
		t.Errorf("after a refused approve: status %q, state %q, err %v; want pending and on", stored.Status, r.Kind.State(), err)
	}

	wait, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	if err != nil || wait < 1 {
		t.Fatalf("Retry-After = %q, want whole seconds, at least 1", rec.Header().Get("Retry-After"))
	}
	r.Clock.Advance(time.Duration(wait) * time.Second)
	if rec := send(h, "POST", approve, apitest.PersonToken); rec.Code != 200 || r.Kind.State() != "off" {
		t.Errorf("approve after the wait = %d %s, state %q; want 200 and off", rec.Code, rec.Body, r.Kind.State())
	}
}

// countingGate counts the calls that reach the gate.
type countingGate struct {
	errStub
	calls atomic.Int64
}

func (c *countingGate) List(context.Context, gate.Filter) ([]gate.Intervention, error) {
	c.calls.Add(1)
	return nil, nil
}

func (c *countingGate) Approve(context.Context, uuid.UUID, gate.Principal, string) (gate.Intervention, error) {
	c.calls.Add(1)
	return gate.Intervention{}, nil
}

func TestARequestPastTheLimitNeverReachesTheGate(t *testing.T) {
	r := apitest.NewRig(t)
	g := &countingGate{}
	d := rigDeps(r)
	d.Gate = g
	h := limited(r, r.Tokens, d)
	served(h, apitest.PersonToken, allowance)
	send(h, "GET", "/v1/interventions", apitest.PersonToken)
	send(h, "POST", "/v1/interventions/"+uuid.NewString()+"/approve", apitest.PersonToken)
	if got := g.calls.Load(); got != 0 {
		t.Errorf("%d refused requests reached the gate", got)
	}
}

func TestOnePrincipalAtItsLimitLeavesAnotherItsWholeAllowance(t *testing.T) {
	r := apitest.NewRig(t)
	h := limited(r, r.Tokens, rigDeps(r))
	if got := served(h, apitest.PersonToken, 2*allowance); got != allowance {
		t.Fatalf("p1 was served %d, want %d", got, allowance)
	}
	if got := served(h, apitest.Person2Token, 2*allowance); got != allowance {
		t.Errorf("p2 was served %d with p1 at its limit, want %d", got, allowance)
	}
}

func TestARequestWithoutAValidTokenIs401AndUsesNoAllowance(t *testing.T) {
	r := apitest.NewRig(t)
	h := limited(r, r.Tokens, rigDeps(r))
	refused := func(when string) {
		t.Helper()
		for i := range 2 * allowance {
			token := []string{"", "not-a-known-token-0123456789abcdef012"}[i%2]
			if rec := send(h, "GET", "/v1/me", token); rec.Code != http.StatusUnauthorized {
				t.Fatalf("token %q %s = %d, want 401", token, when, rec.Code)
			}
		}
	}
	refused("before p1 calls")
	if got := served(h, apitest.PersonToken, 2*allowance); got != allowance {
		t.Errorf("p1 was served %d after requests without a valid token, want %d", got, allowance)
	}
	refused("with p1 at its limit")
}

func TestConcurrentRequestsShareExactlyOneAllowancePerPrincipal(t *testing.T) {
	r := apitest.NewRig(t)
	h := limited(r, r.Tokens, rigDeps(r))
	tokens := []string{apitest.PersonToken, apitest.Person2Token}
	counts := make([]atomic.Int64, len(tokens))
	var wg sync.WaitGroup
	for i := range 200 {
		wg.Go(func() {
			who := i % len(tokens)
			counts[who].Add(int64(served(h, tokens[who], 1)))
		})
	}
	wg.Wait()
	for who := range tokens {
		if got := counts[who].Load(); got != allowance {
			t.Errorf("principal %d was served %d of 100 concurrent requests, want %d", who+1, got, allowance)
		}
	}
}
