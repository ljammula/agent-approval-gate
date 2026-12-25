// Package app builds and serves an application assembled from business modules.
package app

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/ljammula/agent-approval-gate/console"
	"github.com/ljammula/agent-approval-gate/core/api/a2aapi"
	"github.com/ljammula/agent-approval-gate/core/api/httpapi"
	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
	"github.com/ljammula/agent-approval-gate/core/report"
	"github.com/ljammula/agent-approval-gate/core/router"
	"github.com/ljammula/agent-approval-gate/core/store/postgres"
)

type Agent struct {
	ID    string
	Owns  []string
	Kinds []gate.Kind
	Tools []string
}

type Module struct {
	Actions   []gate.ActionKind
	Alerts    router.Alerts
	Tools     []mcpapi.Tool
	Agents    []Agent
	Scheduled map[string]time.Duration
	// Inbox files and finds the requests that outside agents send over A2A. Nil: the agent card
	// and /a2a are not served, and Card is ignored.
	Inbox a2aapi.Inbox
	Card  a2aapi.Card
}

type TokenInfo interface{ Agents() []string }

// App is a built application: the handler that serves it and the sweep that settles outcomes.
type App struct {
	Handler  http.Handler
	Outcomes *outcome.Service
}

// Handler wires one business module to the durable gate, router, reports, and APIs. It is Build
// for callers that serve requests and do not run the outcome sweep.
func Handler(pool *pgxpool.Pool, a auth.Authenticator, clk gate.Clock, m Module, tokens TokenInfo) (http.Handler, error) {
	built, err := Build(pool, a, clk, m, tokens)
	if err != nil {
		return nil, err
	}
	return built.Handler, nil
}

// Build wires one business module to the durable gate, router, reports, outcomes and APIs.
func Build(pool *pgxpool.Pool, a auth.Authenticator, clk gate.Clock, m Module, tokens TokenInfo) (*App, error) {
	known := map[string]bool{}
	if tokens != nil {
		for _, id := range tokens.Agents() {
			known[id] = true
		}
	}
	principals, owners, allow := map[string]gate.Allow{}, map[string][]string{}, map[string][]string{}
	for _, agent := range m.Agents {
		if agent.ID == "" || !known[agent.ID] {
			return nil, fmt.Errorf("module agent %q is not an agent principal in the token file", agent.ID)
		}
		if _, dup := principals[agent.ID]; dup {
			return nil, fmt.Errorf("duplicate module agent %q", agent.ID)
		}
		principals[agent.ID] = gate.Allow{Actions: agent.Kinds}
		owners[agent.ID] = agent.Owns
		allow[agent.ID] = agent.Tools
	}
	gs, ts, rs, outs := postgres.NewGateStore(pool), postgres.NewTaskStore(pool), postgres.NewReportStore(pool), postgres.NewOutcomeStore(pool)
	g, err := gate.New(gs, clk, gate.Config{Actions: m.Actions, Principals: principals})
	if err != nil {
		return nil, err
	}
	rt, err := router.New(ts, m.Alerts, clk, router.Registry{Owners: owners, Scheduled: m.Scheduled}, 0)
	if err != nil {
		return nil, err
	}
	reports := report.New(ts, rs, clk)
	for _, name := range []string{mcpapi.ListOutcomesName, mcpapi.ListLedgerName} {
		if slices.ContainsFunc(m.Tools, func(t mcpapi.Tool) bool { return t.Name == name }) {
			return nil, fmt.Errorf("module tool %q: the name is taken by a tool the app adds", name)
		}
	}
	mcp, err := mcpapi.New(mcpapi.Deps{Gate: g, Router: rt, Reports: reports, Ledger: g}, mcpapi.Config{Extra: append(slices.Clone(m.Tools), mcpapi.ListOutcomes(outs), mcpapi.ListLedger(g)), Allow: allow})
	if err != nil {
		return nil, err
	}
	rpc, card, err := a2aRoutes(m, g, a)
	if err != nil {
		return nil, err
	}
	h := routes(secure(a, httpapi.New(httpapi.Deps{Gate: g, Reports: reports, Outcomes: outs, Now: clk.Now})), secure(a, mcp), rpc, card)
	return &App{Handler: h, Outcomes: outcome.New(gs, outs, clk, m.Actions)}, nil
}

// secure puts a handler behind a token and admits only the roles it was built for: an agent or a
// person. It is an allow-list: the outside role, and any role added later, reaches nothing here
// until this line names it. The people's API and the agent tools do not check roles themselves.
func secure(a auth.Authenticator, h http.Handler) http.Handler {
	return auth.Require(a)(auth.AllowRoles(gate.RoleAgent, gate.RolePerson)(h))
}

// a2aRoutes builds the inbox endpoint and its public card; both are nil without an Inbox.
func a2aRoutes(m Module, ledger a2aapi.Ledger, a auth.Authenticator) (rpc, card http.Handler, err error) {
	if m.Inbox == nil {
		return nil, nil, nil
	}
	// An inbox that wants the ledger (to count a principal's undecided filings) gets the gate's.
	if b, ok := m.Inbox.(interface{ BindLedger(a2aapi.Ledger) }); ok {
		b.BindLedger(ledger)
	}
	srv, err := a2aapi.New(a2aapi.Deps{Inbox: m.Inbox, Ledger: ledger, Card: m.Card})
	if err != nil {
		return nil, nil, err
	}
	return auth.Require(a)(auth.AllowRoles(auth.RoleOutside)(srv.RPCHandler())), srv.CardHandler(), nil
}

// routes mounts the authenticated APIs, the inbox when there is one, and the console, health
// check and agent card that need no token.
func routes(v1, mcp, rpc, card http.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Handle("/console/", console.Handler())
	mux.Handle("/console", http.RedirectHandler("/console/", http.StatusMovedPermanently))
	mux.Handle("/v1/", extractTrace(v1))
	mux.Handle("/mcp", extractTrace(mcp))
	if rpc != nil {
		// No method prefix: the role check runs before the method check, as on every route.
		mux.Handle("/a2a", newRootSpan(rpc))
		mux.Handle("GET /.well-known/agent-card.json", card)
	}
	return mux
}

// Main loads development settings, migrates Postgres, builds the module, and serves it. It
// returns the error that stopped it, so the caller's deferred calls (span flushes) run before
// it exits.
func Main(name string, build func(gate.Clock) (Module, error)) error {
	if err := mainRun(name, build); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	return postgres.Migrate(ctx, db)
}

func LoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ShutdownTimeout is how long Serve lets running requests finish: an approval in flight may
// run a kind's Execute for up to gate.ExecuteTimeout.
const ShutdownTimeout = gate.ExecuteTimeout + 10*time.Second

func Serve(ctx context.Context, addr string, h http.Handler) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return serve(ctx, ln, h, ShutdownTimeout)
}

// serve serves h on ln until ctx ends, then waits up to shutdownTimeout for running requests.
func serve(ctx context.Context, ln net.Listener, h http.Handler, shutdownTimeout time.Duration) error {
	log.Printf("aag listening on %s", ln.Addr())
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	errC := make(chan error, 1)
	go func() { errC <- srv.Serve(ln) }()
	select {
	case err := <-errC:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// extractTrace continues the caller's trace: it reads a W3C traceparent header into the request
// context, so the gate's spans become children of the agent's step.
func extractTrace(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := propagation.TraceContext{}.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// newRootSpan starts a fresh trace for a request from outside. An outside caller's traceparent
// is not adopted as the parent: it would let a stranger place our spans in a trace of its choosing.
// The caller's span context is kept as a link, so a person can still follow it.
func newRootSpan(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remote := trace.SpanContextFromContext(propagation.TraceContext{}.Extract(context.Background(), propagation.HeaderCarrier(r.Header)))
		var links []trace.Link
		if remote.IsValid() {
			links = append(links, trace.Link{SpanContext: remote})
		}
		ctx, span := otel.Tracer("aag/a2a").Start(r.Context(), "a2a.request", trace.WithNewRoot(), trace.WithLinks(links...))
		defer span.End()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
