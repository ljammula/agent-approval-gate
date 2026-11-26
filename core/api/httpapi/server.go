// Package httpapi is how people reach the gate and the reports over HTTP. Every route needs a
// principal that the auth middleware put in the request's context; the gate and the report rules
// decide what that principal may do.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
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

// Deps are what the API is built from.
type Deps struct {
	Gate    Gate
	Reports Reports
	Log     *slog.Logger // nil: slog.Default()
}

type server struct{ Deps }

// handler serves one request for an authenticated principal; it returns the body to send with 200
// or the error to map.
type handler func(r *http.Request, by gate.Principal) (any, error)

// New returns the routes under /v1. Wrap it in auth.Require: without a principal every route
// answers 401.
func New(d Deps) http.Handler {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	s := &server{d}
	mux := http.NewServeMux()
	mux.Handle("GET /v1/interventions", s.serve(s.listInterventions))
	mux.Handle("GET /v1/interventions/{id}", s.serve(s.getIntervention))
	mux.Handle("POST /v1/interventions/{id}/approve", s.serve(s.approve))
	mux.Handle("POST /v1/interventions/{id}/reject", s.serve(s.reject))
	mux.Handle("GET /v1/reports", s.serve(s.listReports))
	mux.Handle("GET /v1/reports/{id}", s.serve(s.getReport))
	mux.Handle("POST /v1/reports/{id}/ack", s.serve(s.ack))
	return mux
}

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
