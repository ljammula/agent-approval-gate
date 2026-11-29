package auth_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

const (
	agentToken   = "agent-a1-token-0123456789abcdef0123"
	personToken  = "person-p1-token-0123456789abcdef01"
	outsideToken = "outside-o1-token-0123456789abcdef0"
)

func load(t *testing.T) *auth.DevTokens {
	t.Helper()
	d, err := auth.ParseDevTokens(strings.NewReader(
		`{"tokens":[{"token":"` + agentToken + `","id":"a1","role":"agent"},{"token":"` + personToken + `","id":"p1","role":"person"},{"token":"` + outsideToken + `","id":"o1","role":"outside"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func request(header string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if header != "" {
		r.Header.Set("Authorization", header)
	}
	return r
}

func TestDevTokensRefuseWeakOrBrokenEntriesAtLoad(t *testing.T) {
	cases := map[string]string{
		"short token":   `{"tokens":[{"token":"0123456789012345678901234567890","id":"a1","role":"agent"}]}`,
		"empty id":      `{"tokens":[{"token":"` + agentToken + `","id":"","role":"agent"}]}`,
		"blank id":      `{"tokens":[{"token":"` + agentToken + `","id":"  ","role":"agent"}]}`,
		"unknown role":  `{"tokens":[{"token":"` + agentToken + `","id":"a1","role":"admin"}]}`,
		"no tokens":     `{"tokens":[]}`,
		"unknown field": `{"tokens":[{"token":"` + agentToken + `","id":"a1","role":"agent","extra":1}]}`,
		"not JSON":      `tokens`,
		"id twice, same role": `{"tokens":[{"token":"` + agentToken + `","id":"a1","role":"agent"},` +
			`{"token":"` + personToken + `","id":"a1","role":"agent"}]}`,
		"id twice, other role": `{"tokens":[{"token":"` + agentToken + `","id":"a1","role":"agent"},` +
			`{"token":"` + personToken + `","id":"a1","role":"person"}]}`,
		"trailing object": `{"tokens":[{"token":"` + agentToken + `","id":"a1","role":"agent"}]} {}`,
		"trailing brace":  `{"tokens":[{"token":"` + agentToken + `","id":"a1","role":"agent"}]}}`,
		"token twice": `{"tokens":[{"token":"` + agentToken + `","id":"a1","role":"agent"},` +
			`{"token":"` + agentToken + `","id":"p1","role":"person"}]}`,
	}
	for name, file := range cases {
		if _, err := auth.ParseDevTokens(strings.NewReader(file)); err == nil {
			t.Errorf("%s: ParseDevTokens succeeded, want an error", name)
		}
	}
	exact := strings.Repeat("x", auth.MinTokenLen)
	if _, err := auth.ParseDevTokens(strings.NewReader(`{"tokens":[{"token":"` + exact + `","id":"a1","role":"agent"}]}`)); err != nil {
		t.Errorf("a token of exactly %d bytes: %v", auth.MinTokenLen, err)
	}
}

func TestDevTokensAuthenticateByBearerToken(t *testing.T) {
	d := load(t)
	got, err := d.Authenticate(request("Bearer " + agentToken))
	if err != nil || got != (gate.Principal{ID: "a1", Role: gate.RoleAgent}) {
		t.Errorf("agent token = %+v, %v", got, err)
	}
	got, err = d.Authenticate(request("bearer " + personToken))
	if err != nil || got != (gate.Principal{ID: "p1", Role: gate.RolePerson}) {
		t.Errorf("person token = %+v, %v", got, err)
	}
	got, err = d.Authenticate(request("Bearer " + outsideToken))
	if err != nil || got != (gate.Principal{ID: "o1", Role: auth.RoleOutside}) {
		t.Errorf("outside token = %+v, %v", got, err)
	}
	for name, header := range map[string]string{
		"no header":      "",
		"wrong token":    "Bearer " + agentToken + "x",
		"prefix":         "Bearer " + agentToken[:10],
		"wrong scheme":   "Basic " + agentToken,
		"no scheme":      agentToken,
		"empty token":    "Bearer ",
		"token in lower": "Bearer " + strings.ToUpper(agentToken),
	} {
		if _, err := d.Authenticate(request(header)); err != auth.ErrUnauthenticated {
			t.Errorf("%s: err = %v, want ErrUnauthenticated", name, err)
		}
	}
}

func TestRequireGivesTheHandlerThePrincipalOr401(t *testing.T) {
	var seen gate.Principal
	h := auth.Require(load(t))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ = auth.PrincipalFrom(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request("Bearer "+personToken))
	if rec.Code != http.StatusNoContent || seen != (gate.Principal{ID: "p1", Role: gate.RolePerson}) {
		t.Errorf("valid token: status %d, principal %+v", rec.Code, seen)
	}
	seen = gate.Principal{}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request("Bearer wrong"))
	if rec.Code != http.StatusUnauthorized || seen != (gate.Principal{}) ||
		rec.Body.String() != `{"error":"unauthenticated"}`+"\n" || rec.Header().Get("WWW-Authenticate") == "" {
		t.Errorf("wrong token: status %d, body %q, principal %+v", rec.Code, rec.Body.String(), seen)
	}
}

// fixedRole authenticates every request as one principal, to reach a role the token file refuses.
type fixedRole gate.Principal

func (f fixedRole) Authenticate(*http.Request) (gate.Principal, error) { return gate.Principal(f), nil }

func TestAllowRolesLetsOnlyTheListedRolesThrough(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h := auth.Require(load(t))(auth.AllowRoles(gate.RoleAgent, gate.RolePerson)(ok))
	for token, want := range map[string]int{agentToken: 204, personToken: 204, outsideToken: 403, "wrong": 401} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, request("Bearer "+token))
		if rec.Code != want {
			t.Errorf("token %.8s: status %d, want %d", token, rec.Code, want)
		}
	}
	for _, role := range []gate.Role{"admin", "", "AGENT"} {
		rec := httptest.NewRecorder()
		auth.Require(fixedRole{ID: "x1", Role: role})(auth.AllowRoles(gate.RoleAgent, gate.RolePerson)(ok)).ServeHTTP(rec, request(""))
		if rec.Code != http.StatusForbidden {
			t.Errorf("role %q: status %d, want 403", role, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	auth.Require(load(t))(auth.AllowRoles(auth.RoleOutside)(ok)).ServeHTTP(rec, request("Bearer "+agentToken))
	if rec.Code != http.StatusForbidden {
		t.Errorf("agent on an outside-only route: status %d, want 403", rec.Code)
	}
}
