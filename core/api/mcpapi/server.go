package mcpapi

// Pattern: Model Context Protocol. Sources: Gulli, "Agentic Design Patterns" (Model Context
// Protocol); the MCP specification's streamable HTTP transport.
//
// Problem: every agent would need its own glue to reach the gate, the router and the reports, and
// a tool list that every caller sees lets a person's token or a narrow agent reach what it must
// not.
//
// Flow:
//
//	1. agent    sends a bearer token and an MCP request to /mcp
//	2. auth     the middleware turns the token into a principal (core/auth)
//	3. guard    serverFor builds a server holding only the tools that principal may use
//	4. tool     the tool the agent named runs with the principal, never with an id from the body
//	5. gate     claim, propose, report and finish go to the router, the gate and the reports,
//	            which enforce the rules; a refusal comes back as a tool error in the same words
//	            the HTTP API uses, and any other error as the tool error "internal" marked
//	            _meta["aag/error"]="failure", which is the one a client may retry
//
// Switch: Config.Allow, a map from an agent's principal ID to the extra tools it may use. A tool
// that is not in the agent's entry is neither listed nor callable (default deny); a person
// principal gets no tools.
//
// Scenario: the walk. Agent a1 claims the task for a stuck widget, proposes a reset of it, and a
// person approves it over HTTP; the action runs and a1 finishes the task. The same agent token
// cannot approve, and the person's token cannot claim.
//
// Cost: one small server built for each request (the transport is stateless), and a tool
// surface to keep narrow: each extra tool is an attack surface.
//
// Not for: a single tool used in one place, or any action that moves something: those go through
// propose and a person's approval, never through an extra tool.
//
// Eval: TestAgentClaimsProposesReportsAndFinishes, TestPersonSeesNoToolsAndCannotCall,
// TestExtraToolNeedsAnAllowEntry, TestProposeReturnsTheStoredIntervention,
// TestProposeRetryWithTheSameKeyReturnsTheSameIntervention.
//
// Walk: make demo-api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ljammula/agent-approval-gate/core/api/wire"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/report"
	"github.com/ljammula/agent-approval-gate/core/router"
)

// Gate is what the tools need of the gate.
type Gate interface {
	Propose(ctx context.Context, by gate.Principal, p gate.Proposal) (gate.Intervention, error)
}

// Router is what the tools need of the router.
type Router interface {
	Claim(ctx context.Context, by gate.Principal, agent string) (*router.Task, error)
	Finish(ctx context.Context, by gate.Principal, id uuid.UUID, outcome router.Outcome, note string) error
}

// Reports is what the tools need of the report rules.
type Reports interface {
	Submit(ctx context.Context, by gate.Principal, taskID uuid.UUID, title, body string, evidence []string) (report.Report, error)
}

// Ledger is the agent's memory of a subject: the interventions made about it.
type Ledger interface {
	List(ctx context.Context, f gate.Filter) ([]gate.Intervention, error)
}

// Deps are what the tools are built from.
type Deps struct {
	Gate    Gate
	Router  Router
	Reports Reports
	Ledger  Ledger
}

// Config sets what the server offers beyond the core tools.
type Config struct {
	// Extra are tools added to the core ones. An agent sees one only when Allow lists it.
	Extra []Tool
	// Allow maps an agent's principal ID to the names of the extra tools it may use.
	Allow map[string][]string
	Log   *slog.Logger // nil: slog.Default()
}

// server holds what every per-request server is built from.
type server struct {
	deps  Deps
	extra map[string]Tool
	// schemas are the extra tools' input schemas, resolved when the server is built.
	schemas map[string]*jsonschema.Resolved
	allow   map[string][]string
	log     *slog.Logger
}

// New returns the MCP endpoint. Wrap it in auth.Require: a request without a principal gets 401.
// It fails on an extra tool that has no name, handler or schema, shares a name with another tool
// or with a core tool, whose input schema does not resolve, or an Allow entry that names a tool that does not exist.
func New(d Deps, cfg Config) (http.Handler, error) {
	s := &server{deps: d, extra: map[string]Tool{}, schemas: map[string]*jsonschema.Resolved{}, allow: cfg.Allow, log: cfg.Log}
	if s.log == nil {
		s.log = slog.Default()
	}
	if err := s.registerExtras(cfg.Extra); err != nil {
		return nil, err
	}
	for id, names := range cfg.Allow {
		for _, n := range names {
			if _, ok := s.extra[n]; !ok {
				return nil, fmt.Errorf("agent %q may use unknown extra tool %q", id, n)
			}
		}
	}
	h := mcp.NewStreamableHTTPHandler(s.serverFor, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return requirePrincipal(h), nil
}

// requirePrincipal refuses a request that reached the endpoint without one.
func requirePrincipal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.PrincipalFrom(r.Context()); !ok {
			auth.WriteUnauthorized(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// serverFor builds the server for the request's principal, holding only the tools the guard
// allows it. A person, or an agent with an empty ID, gets a server with no tools.
func (s *server) serverFor(r *http.Request) *mcp.Server {
	p, _ := auth.PrincipalFrom(r.Context())
	srv := mcp.NewServer(&mcp.Implementation{Name: "agent-approval-gate", Version: "1.0.0"}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
	})
	core, extras := s.guard(p)
	if core {
		s.addCoreTools(srv, p)
	}
	for _, t := range extras {
		s.addExtraTool(srv, p, t)
	}
	return srv
}

// errorMetaKey and failureKind mark, in a tool result's _meta, an error that is no decision of the
// gate. A refusal is isError with the table's text and no marker; a failure is isError with the
// text "internal" and this marker. A client retries only a failure. The Python client holds the
// same two strings (aag/adapters/mcp_http.py); testdata/tool_errors.json pins both.
const (
	errorMetaKey = "aag/error"
	failureKind  = "failure"
)

// toolResult is the tool error for err: the table's text for a known error (a refusal), and for
// anything else "internal", marked as a failure and logged. A call the server saw canceled is a
// failure that is not logged: nothing was decided, so a repeat is safe.
func (s *server) toolResult(tool string, err error) *mcp.CallToolResult {
	if wire.Known(err) {
		return refusal(wire.Message(err))
	}
	if !errors.Is(err, context.Canceled) {
		s.log.Error("tool failed", "tool", tool, "err", err)
	}
	r := refusal(wire.InternalMessage)
	r.Meta = mcp.Meta{errorMetaKey: failureKind}
	return r
}
