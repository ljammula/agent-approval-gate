// Package httpapi is how people reach the gate and the reports over HTTP. Every route needs a
// principal that the auth middleware put in the request's context; the gate and the report rules
// decide what that principal may do.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/api/wire"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
	"github.com/ljammula/agent-approval-gate/core/report"
)

// MaxBodyBytes caps a request body.
const MaxBodyBytes = 64 << 10

// Gate is what the API needs of the gate.
type Gate interface {
	Get(ctx context.Context, id uuid.UUID) (gate.Intervention, error)
	List(ctx context.Context, f gate.Filter) ([]gate.Intervention, error)
	Approve(ctx context.Context, id uuid.UUID, by gate.Principal, note string) (gate.Intervention, error)
	Reject(ctx context.Context, id uuid.UUID, by gate.Principal, note string) (gate.Intervention, error)
}

// Reports is what the API needs of the report rules.
type Reports interface {
	Get(ctx context.Context, id uuid.UUID) (report.Report, error)
	List(ctx context.Context, f report.Filter) ([]report.Report, error)
	Ack(ctx context.Context, by gate.Principal, id uuid.UUID, note string) (report.Report, error)
}

// Outcomes is what the API needs of the outcome store.
type Outcomes interface {
	Get(ctx context.Context, id uuid.UUID) (outcome.Outcome, error)
	List(ctx context.Context, f outcome.Filter) ([]outcome.Outcome, error)
}

// Deps are what the API is built from.
type Deps struct {
	Gate     Gate
	Reports  Reports
	Outcomes Outcomes         // nil: the outcome routes are not served
	Log      *slog.Logger     // nil: slog.Default()
	Now      func() time.Time // nil: time.Now; the request limit reads it
}

type server struct{ Deps }

// handler serves one request for an authenticated principal; it returns the body to send with 200
// or the error to map.
type handler func(r *http.Request, by gate.Principal) (any, error)

// New returns the routes under /v1. Wrap it in auth.Require: without a principal every route
// answers 401. The handler holds each principal's request allowance, so a server builds it once.
func New(d Deps) http.Handler {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	s := &server{d}
	mux := http.NewServeMux()
	mux.Handle("GET /v1/me", s.serve(s.me))
	mux.Handle("GET /v1/interventions", s.serve(s.listInterventions))
	mux.Handle("GET /v1/interventions/{id}", s.serve(s.getIntervention))
	mux.Handle("POST /v1/interventions/{id}/approve", s.serve(s.approve))
	mux.Handle("POST /v1/interventions/{id}/reject", s.serve(s.reject))
	mux.Handle("GET /v1/reports", s.serve(s.listReports))
	mux.Handle("GET /v1/reports/{id}", s.serve(s.getReport))
	mux.Handle("POST /v1/reports/{id}/ack", s.serve(s.ack))
	if d.Outcomes != nil {
		mux.Handle("GET /v1/outcomes", s.serve(s.listOutcomes))
		mux.Handle("GET /v1/interventions/{id}/outcome", s.serve(s.getOutcome))
	}
	return newLimiter(d.Now).limit(jsonMisses(mux))
}

// jsonMisses answers a path no route has with 404 and a method no route allows with 405 (and its
// Allow header), both as JSON; the mux's own answers are plain text.
func jsonMisses(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r) // the mux sets the {id} path value; Handler does not
			return
		}
		probe := &statusProbe{header: http.Header{}}
		h.ServeHTTP(probe, r)
		switch probe.status {
		case http.StatusNotFound:
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		case http.StatusMethodNotAllowed:
			w.Header().Set("Allow", probe.header.Get("Allow"))
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		default: // a redirect to the cleaned path
			h.ServeHTTP(w, r)
		}
	})
}

// statusProbe records the status and headers the mux's own handler would send, and drops the body.
type statusProbe struct {
	header http.Header
	status int
}

func (p *statusProbe) Header() http.Header         { return p.header }
func (p *statusProbe) Write(b []byte) (int, error) { return len(b), nil }
func (p *statusProbe) WriteHeader(code int)        { p.status = code }

// serve runs h for the request's principal and writes its JSON result or mapped error.
func (s *server) serve(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		by, ok := auth.PrincipalFrom(r.Context())
		if !ok {
			s.writeError(w, r, gate.ErrNoPrincipal)
			return
		}
		body, err := h(r, by)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, body)
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// me answers who the request's principal is.
func (s *server) me(_ *http.Request, by gate.Principal) (any, error) {
	return wire.FromPrincipal(by), nil
}
