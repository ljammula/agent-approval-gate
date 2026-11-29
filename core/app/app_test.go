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

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/ljammula/agent-approval-gate/core/api/apitest"
	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/store/postgres/dbtest"
)

func TestRoutesServeTheConsoleAndHealthWithoutATokenButNotTheAPI(t *testing.T) {
	refuse := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	mux := routes(refuse, refuse)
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
	srv := httptest.NewServer(routes(http.NotFoundHandler(), auth.Require(rig.Tokens)(h)))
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
