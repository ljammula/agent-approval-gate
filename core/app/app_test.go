package app

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/ljammula/agent-approval-gate/core/api/a2aapi"
	"github.com/ljammula/agent-approval-gate/core/api/apitest"
	"github.com/ljammula/agent-approval-gate/core/api/httpapi"
	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/store/postgres"
	"github.com/ljammula/agent-approval-gate/core/store/postgres/dbtest"
)

func TestRoutesServeTheConsoleAndHealthWithoutATokenButNotTheAPI(t *testing.T) {
	refuse := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	mux := routes(refuse, refuse, nil, nil)
	for path, want := range map[string]int{"/console/": 200, "/healthz": 200, "/v1/interventions": 401, "/mcp": 401} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/console", nil))
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/console/" {
		t.Errorf("GET /console = %d %q, want a redirect to /console/", rec.Code, rec.Header().Get("Location"))
	}
}

type traceparentTransport struct{ header string }

func (t traceparentTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+apitest.AgentToken)
	r.Header.Set("traceparent", t.header)
	return http.DefaultTransport.RoundTrip(r)
}

func TestProposeSpanIsAChildOfTheCallersTraceparent(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp)))
	prevProp := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTracerProvider(prev); otel.SetTextMapPropagator(prevProp) })

	rig := apitest.NewRig(t)
	h, err := mcpapi.New(mcpapi.Deps{Gate: rig.Gate, Router: rig.Router, Reports: rig.Reports, Ledger: rig.Gate}, mcpapi.Config{})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(routes(http.NotFoundHandler(), secure(rig.Tokens, h), nil, nil))
	t.Cleanup(srv.Close)

	const traceID, spanID = "0af7651916cd43dd8448eb211c80319c", "b7ad6b7169203331"
	tr := &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/mcp", DisableStandaloneSSE: true,
		HTTPClient: &http.Client{Transport: traceparentTransport{"00-" + traceID + "-" + spanID + "-01"}},
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), tr, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "propose", Arguments: map[string]any{
		"kind": "reset", "subject": map[string]any{"kind": "widget", "id": "w1"}, "reason": "stuck",
		"evidence": []string{"e"}, "expect": map[string]string{"state": "on"}, "args": map[string]any{}, "client_key": "k1",
	}})
	if err != nil || res.IsError {
		t.Fatalf("propose: %v %+v", err, res)
	}
	for _, s := range exp.GetSpans() {
		if s.Name == "gate.propose" {
			if s.Parent.SpanID().String() != spanID || s.SpanContext.TraceID().String() != traceID {
				t.Errorf("gate.propose parent %s trace %s, want %s in %s", s.Parent.SpanID(), s.SpanContext.TraceID(), spanID, traceID)
			}
			return
		}
	}
	t.Error("no gate.propose span")
}

func TestServeLetsARunningRequestFinishAtShutdown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
	})
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- serve(ctx, ln, h, 10*time.Second) }()
	got := make(chan int, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String())
		if err != nil {
			got <- 0
			return
		}
		resp.Body.Close()
		got <- resp.StatusCode
	}()
	<-started
	cancel()
	select {
	case err := <-served:
		t.Fatalf("serve returned %v while a request was still running", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if code := <-got; code != http.StatusOK {
		t.Errorf("request status = %d, want 200", code)
	}
	if err := <-served; err != nil {
		t.Errorf("serve = %v, want nil", err)
	}
}

type tokenTransport struct{ token string }

func (t tokenTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+t.token)
	return http.DefaultTransport.RoundTrip(r)
}

func toolsOf(t *testing.T, url, token string) []string {
	t.Helper()
	tr := &mcp.StreamableClientTransport{Endpoint: url + "/mcp", DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: tokenTransport{token}}}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), tr, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	listed, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func TestBuildOffersListOutcomesOnlyToAnAgentThatListsItAndServesOutcomesOverHTTP(t *testing.T) {
	rig := apitest.NewRig(t)
	m := Module{
		Actions: []gate.ActionKind{rig.Kind},
		Agents:  []Agent{{ID: "a1", Kinds: []gate.Kind{"reset"}, Tools: []string{mcpapi.ListOutcomesName}}, {ID: "a2", Kinds: []gate.Kind{"reset"}}},
	}
	built, err := Build(dbtest.NewPool(t), rig.Tokens, rig.Clock, m, rig.Tokens)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(built.Handler)
	t.Cleanup(srv.Close)

	if got := toolsOf(t, srv.URL, apitest.AgentToken); !slices.Contains(got, mcpapi.ListOutcomesName) {
		t.Errorf("a1 tools = %v, want list_outcomes", got)
	}
	if got := toolsOf(t, srv.URL, apitest.Agent2Token); slices.Contains(got, mcpapi.ListOutcomesName) {
		t.Errorf("a2 tools = %v, want no list_outcomes", got)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/v1/outcomes", nil)
	req.Header.Set("Authorization", "Bearer "+apitest.PersonToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, _ := io.ReadAll(resp.Body); resp.StatusCode != 200 || strings.TrimSpace(string(body)) != "[]" {
		t.Errorf("GET /v1/outcomes = %d %q, want 200 []", resp.StatusCode, body)
	}
}

func TestBuildRefusesAModuleToolNamedLikeAnAppTool(t *testing.T) {
	for _, name := range []string{mcpapi.ListOutcomesName, mcpapi.ListLedgerName} {
		rig := apitest.NewRig(t)
		clash := mcpapi.Tool{Name: name, InputSchema: map[string]any{"type": "object"},
			Handle: func(context.Context, gate.Principal, json.RawMessage) (any, error) { return nil, nil }}
		m := Module{Actions: []gate.ActionKind{rig.Kind}, Tools: []mcpapi.Tool{clash}}
		_, err := Build(dbtest.NewPool(t), rig.Tokens, rig.Clock, m, rig.Tokens)
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("Build with a clashing tool = %v, want an error naming %s", err, name)
		}
	}
}

func TestShutdownTimeoutCoversExecute(t *testing.T) {
	if ShutdownTimeout < gate.ExecuteTimeout+10*time.Second {
		t.Errorf("ShutdownTimeout = %v, want at least gate.ExecuteTimeout + 10s", ShutdownTimeout)
	}
}

// stubInbox files nothing; the routing tests only need a port to mount.
type stubInbox struct{}

func (stubInbox) File(context.Context, gate.Principal, a2aapi.Request) (a2aapi.Filed, error) {
	return a2aapi.Filed{TaskID: uuid.New(), Subject: gate.Subject{Kind: "widget", ID: "w1"}, At: apitest.Start}, nil
}

func (stubInbox) Find(context.Context, gate.Principal, uuid.UUID) (a2aapi.Filed, error) {
	return a2aapi.Filed{}, a2aapi.ErrTaskNotFound
}

var testCard = a2aapi.Card{
	Name: "Intake", Description: "files requests", Version: "0.1", URL: "http://example.test/a2a",
	Skills: []a2aapi.Skill{{ID: "file", Name: "File", Description: "files a request", Tags: []string{"intake"}}},
}

const unknownRoleToken = "admin-x9-token-0123456789abcdef012345"

// withUnknownRole adds one token whose role the app has never heard of.
type withUnknownRole struct{ auth.Authenticator }

func (w withUnknownRole) Authenticate(r *http.Request) (gate.Principal, error) {
	if r.Header.Get("Authorization") == "Bearer "+unknownRoleToken {
		return gate.Principal{ID: "x9", Role: "admin"}, nil
	}
	return w.Authenticator.Authenticate(r)
}

// inboxServer mounts the routes the way Build does, over the rig, with or without an inbox.
func inboxServer(t *testing.T, inbox a2aapi.Inbox) (*httptest.Server, *apitest.Rig) {
	t.Helper()
	rig := apitest.NewRig(t)
	authn := withUnknownRole{rig.Tokens}
	mcpH, err := mcpapi.New(mcpapi.Deps{Gate: rig.Gate, Router: rig.Router, Reports: rig.Reports, Ledger: rig.Gate}, mcpapi.Config{})
	if err != nil {
		t.Fatal(err)
	}
	v1 := httpapi.New(httpapi.Deps{Gate: rig.Gate, Reports: rig.Reports, Outcomes: rig.Outcomes})
	rpc, card, err := a2aRoutes(Module{Inbox: inbox, Card: testCard}, rig.Gate, authn)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(routes(secure(authn, v1), secure(authn, mcpH), rpc, card))
	t.Cleanup(srv.Close)
	return srv, rig
}

func status(t *testing.T, method, url, token, body string) int {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("A2A-Version", "1.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestOutsideRoleGets403OnTheV1APIAndTheMCPEndpoint(t *testing.T) {
	srv, rig := inboxServer(t, stubInbox{})
	iv := rig.Propose(t, "k1")
	for _, path := range []string{"/v1/me", "/v1/interventions", "/v1/interventions/" + iv.ID.String()} {
		if got := status(t, "GET", srv.URL+path, apitest.OutsideToken, ""); got != http.StatusForbidden {
			t.Errorf("outside GET %s = %d, want 403", path, got)
		}
		if got := status(t, "GET", srv.URL+path, apitest.PersonToken, ""); got != http.StatusOK {
			t.Errorf("person GET %s = %d, want 200", path, got)
		}
	}
	for _, path := range []string{"/v1/interventions/" + iv.ID.String() + "/approve", "/v1/interventions/" + iv.ID.String() + "/reject"} {
		if got := status(t, "POST", srv.URL+path, apitest.OutsideToken, `{"note":"x"}`); got != http.StatusForbidden {
			t.Errorf("outside POST %s = %d, want 403", path, got)
		}
	}
	if got, _ := rig.Gate.Get(context.Background(), iv.ID); got.Status != gate.StatusPending {
		t.Errorf("the outside call changed the intervention: %s", got.Status)
	}
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func TestOutsideTokenCannotUseMCPAndProposeIsRefused(t *testing.T) {
	srv, rig := inboxServer(t, stubInbox{})
	tr := &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/mcp", DisableStandaloneSSE: true,
		HTTPClient: &http.Client{Transport: bearerTransport{apitest.OutsideToken}},
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), tr, nil)
	if err == nil {
		t.Cleanup(func() { _ = session.Close() })
		if res, lerr := session.ListTools(context.Background(), nil); lerr == nil && len(res.Tools) > 0 {
			t.Errorf("outside token lists %d tools", len(res.Tools))
		}
		res, cerr := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "propose", Arguments: map[string]any{
			"kind": "reset", "subject": map[string]any{"kind": "widget", "id": "w1"}, "reason": "x",
			"evidence": []string{"e"}, "expect": map[string]string{"state": "on"}, "args": map[string]any{}, "client_key": "k9",
		}})
		if cerr == nil && !res.IsError {
			t.Errorf("outside token proposed: %+v", res)
		}
	}
	if got, _ := rig.Gate.List(context.Background(), gate.Filter{}); len(got) != 0 {
		t.Errorf("the outside token left %d interventions", len(got))
	}
	if got := status(t, "POST", srv.URL+"/mcp", apitest.OutsideToken, `{}`); got != http.StatusForbidden {
		t.Errorf("outside POST /mcp = %d, want 403", got)
	}
}

func TestInboxMountsTheCardAndA2AAndOnlyTheOutsideRoleUsesIt(t *testing.T) {
	srv, _ := inboxServer(t, stubInbox{})
	body := `{"jsonrpc":"2.0","id":1,"method":"GetTask","params":{"id":"` + uuid.NewString() + `"}}`
	for _, c := range []struct {
		method, path, token string
		want                int
	}{
		{"GET", "/.well-known/agent-card.json", "", 200},
		{"POST", "/a2a", apitest.OutsideToken, 200},
		{"POST", "/a2a", apitest.AgentToken, 403},
		{"POST", "/a2a", apitest.PersonToken, 403},
		{"POST", "/a2a", "", 401},
	} {
		if got := status(t, c.method, srv.URL+c.path, c.token, body); got != c.want {
			t.Errorf("%s %s with %.8q = %d, want %d", c.method, c.path, c.token, got, c.want)
		}
	}
}

func TestNilInboxMountsNeitherTheCardNorA2A(t *testing.T) {
	srv, _ := inboxServer(t, nil)
	for _, c := range []struct{ method, path string }{{"GET", "/.well-known/agent-card.json"}, {"POST", "/a2a"}} {
		if got := status(t, c.method, srv.URL+c.path, apitest.OutsideToken, `{}`); got != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", c.method, c.path, got)
		}
	}
}

func TestBuildRefusesAnInboxWithAnIncompleteCard(t *testing.T) {
	if _, _, err := a2aRoutes(Module{Inbox: stubInbox{}}, apitest.NewRig(t).Gate, nil); err == nil {
		t.Error("an inbox with an empty card was accepted")
	}
}

func TestAnUnknownRoleGets403EverywhereAndAnAgentOrPersonIsNotAnOutsideCaller(t *testing.T) {
	srv, _ := inboxServer(t, stubInbox{})
	for _, c := range []struct{ method, path string }{
		{"GET", "/v1/me"}, {"GET", "/v1/interventions"}, {"POST", "/mcp"}, {"POST", "/a2a"}, {"GET", "/a2a"},
	} {
		if got := status(t, c.method, srv.URL+c.path, unknownRoleToken, `{}`); got != http.StatusForbidden {
			t.Errorf("unknown role %s %s = %d, want 403", c.method, c.path, got)
		}
	}
	// The role check runs before the method check on /a2a.
	for token, want := range map[string]int{apitest.OutsideToken: 405, apitest.PersonToken: 403, "": 401} {
		if got := status(t, "GET", srv.URL+"/a2a", token, ""); got != want {
			t.Errorf("GET /a2a with %.8q = %d, want %d", token, got, want)
		}
	}
}

// spanInbox records the trace the request carried into the inbox.
type spanInbox struct {
	stubInbox
	seen trace.SpanContext
}

func (s *spanInbox) File(ctx context.Context, by gate.Principal, r a2aapi.Request) (a2aapi.Filed, error) {
	s.seen = trace.SpanContextFromContext(ctx)
	return s.stubInbox.File(ctx, by, r)
}

func TestA2ARequestStartsANewTraceAndOnlyLinksTheCallers(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp)))
	t.Cleanup(func() { otel.SetTracerProvider(prev) })

	inbox := &spanInbox{}
	srv, _ := inboxServer(t, inbox)
	const traceID, spanID = "0af7651916cd43dd8448eb211c80319c", "b7ad6b7169203331"
	body := `{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{"message":{"messageId":"m1","role":"ROLE_USER","parts":[{"data":{"claim_code":"late"}}]}}}`
	req, _ := http.NewRequest("POST", srv.URL+"/a2a", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+apitest.OutsideToken)
	req.Header.Set("A2A-Version", "1.0")
	req.Header.Set("traceparent", "00-"+traceID+"-"+spanID+"-01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if !inbox.seen.IsValid() || inbox.seen.TraceID().String() == traceID {
		t.Fatalf("the inbox ran in trace %s, want a new trace that is not the caller's %s", inbox.seen.TraceID(), traceID)
	}
	for _, sp := range exp.GetSpans() {
		if sp.Name != "a2a.request" {
			continue
		}
		if sp.Parent.IsValid() || sp.SpanContext.TraceID().String() == traceID {
			t.Errorf("a2a.request has parent %s in trace %s, want a new root", sp.Parent.SpanID(), sp.SpanContext.TraceID())
		}
		if len(sp.Links) != 1 || sp.Links[0].SpanContext.TraceID().String() != traceID || sp.Links[0].SpanContext.SpanID().String() != spanID {
			t.Errorf("links = %+v, want one to the caller's span", sp.Links)
		}
		return
	}
	t.Error("no a2a.request span")
}

// bindingInbox wants the gate's ledger, as an inbox that counts undecided filings does.
type bindingInbox struct {
	stubInbox
	ledger a2aapi.Ledger
}

func (b *bindingInbox) BindLedger(l a2aapi.Ledger) { b.ledger = l }

func TestAnInboxThatWantsTheLedgerGetsTheGates(t *testing.T) {
	rig := apitest.NewRig(t)
	in := &bindingInbox{}
	if _, _, err := a2aRoutes(Module{Inbox: in, Card: testCard}, rig.Gate, rig.Tokens); err != nil {
		t.Fatal(err)
	}
	if in.ledger == nil {
		t.Error("the inbox was not given the ledger")
	}
}

// spendV1 sends /v1 requests with the token until one gets 429; the rig's clock stands still, so
// the allowance does not refill meanwhile.
func spendV1(t *testing.T, url, token string) {
	t.Helper()
	for range 61 {
		if status(t, "GET", url+"/v1/me", token, "") == http.StatusTooManyRequests {
			return
		}
	}
	t.Fatal("61 requests to /v1 and none got 429")
}

// builtServer serves what Build makes of the rig's kind over a fresh Postgres schema, on the rig's clock.
func builtServer(t *testing.T) (*httptest.Server, *apitest.Rig, *pgxpool.Pool) {
	t.Helper()
	rig, pool := apitest.NewRig(t), dbtest.NewPool(t)
	m := Module{Actions: []gate.ActionKind{rig.Kind}, Agents: []Agent{{ID: "a1", Kinds: []gate.Kind{"reset"}}}}
	built, err := Build(pool, rig.Tokens, rig.Clock, m, rig.Tokens)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(built.Handler)
	t.Cleanup(srv.Close)
	return srv, rig, pool
}

func TestAnApprovePastTheRequestLimitLeavesTheStoredRowPendingUntilTheClockMoves(t *testing.T) {
	srv, rig, pool := builtServer(t)
	g, err := gate.New(postgres.NewGateStore(pool), rig.Clock, gate.Config{
		Actions: []gate.ActionKind{rig.Kind}, Principals: map[string]gate.Allow{"a1": {Actions: []gate.Kind{"reset"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rig.Gate = g // propose into the server's database
	iv := rig.Propose(t, "k1")
	path := srv.URL + "/v1/interventions/" + iv.ID.String()

	spendV1(t, srv.URL, apitest.PersonToken)
	if got := status(t, "POST", path+"/approve", apitest.PersonToken, `{"note":"go"}`); got != http.StatusTooManyRequests {
		t.Errorf("p1 approving past the limit = %d, want 429", got)
	}
	if stored, err := g.Get(context.Background(), iv.ID); err != nil || stored.Status != gate.StatusPending {
		t.Errorf("row after the refused approve = %q, %v; want pending", stored.Status, err)
	}
	if got := status(t, "GET", path, apitest.Person2Token, ""); got != http.StatusOK {
		t.Errorf("p2 with p1 at its limit = %d, want 200", got)
	}
	rig.Clock.Advance(time.Second)
	if got := status(t, "POST", path+"/approve", apitest.PersonToken, `{"note":"go"}`); got != http.StatusOK || rig.Kind.State() != "off" {
		t.Errorf("p1 approving a second later = %d, state %q; want 200 and off", got, rig.Kind.State())
	}
}

func TestTheRequestLimitCoversOnlyV1(t *testing.T) {
	srv, _, _ := builtServer(t)
	spendV1(t, srv.URL, apitest.AgentToken)
	for range 61 {
		if got := status(t, "POST", srv.URL+"/mcp", apitest.AgentToken, `{}`); got == http.StatusTooManyRequests {
			t.Fatal("POST /mcp past the /v1 limit = 429, want no limit")
		}
	}
	if got := toolsOf(t, srv.URL, apitest.AgentToken); len(got) == 0 {
		t.Error("a1 lists no MCP tools past its /v1 limit")
	}
	for _, path := range []string{"/healthz", "/console/"} {
		if got := status(t, "GET", srv.URL+path, apitest.AgentToken, ""); got != http.StatusOK {
			t.Errorf("GET %s past the /v1 limit = %d, want 200", path, got)
		}
	}
}

func TestAnOutsideCallerIsRefusedByRoleAndNeverLimited(t *testing.T) {
	srv, _ := inboxServer(t, stubInbox{})
	for range 61 {
		if got := status(t, "GET", srv.URL+"/v1/me", apitest.OutsideToken, ""); got != http.StatusForbidden {
			t.Fatalf("outside GET /v1/me = %d, want 403", got)
		}
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"GetTask","params":{"id":"` + uuid.NewString() + `"}}`
	if got := status(t, "POST", srv.URL+"/a2a", apitest.OutsideToken, body); got != http.StatusOK {
		t.Errorf("outside POST /a2a = %d, want 200", got)
	}
}
