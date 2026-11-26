package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/ljammula/agent-approval-gate/core/api/httpapi"
	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/report"
	"github.com/ljammula/agent-approval-gate/core/router"
	"github.com/ljammula/agent-approval-gate/core/store/postgres"
)

// systemClock is the wall clock.
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

// demoWidgets are the widgets the dev server starts with that are on; w2 starts off.
var demoWidgets = []string{"w1", "w3"}

// migrate brings the schema on pool's search path up to date.
func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	db := stdlib.OpenDBFromPool(pool)
	defer func(db *sql.DB) { _ = db.Close() }(db)
	return postgres.Migrate(ctx, db)
}

// newApp wires the gate, router and reports over Postgres with the demo widgets, and mounts /v1
// (people) and /mcp (agents) behind the authenticator. Every agent token may propose a reset and read a widget; the
// first agent in the token file owns the "stuck" alerts.
func newApp(pool *pgxpool.Pool, tokens *auth.DevTokens, clk systemClock) (http.Handler, error) {
	agents := tokens.Agents()
	if len(agents) == 0 {
		return nil, fmt.Errorf("the token file needs at least one agent")
	}
	w := newWidgets(clk.Now(), demoWidgets...)
	principals := map[string]gate.Allow{}
	owners := map[string][]string{}
	readTools := map[string][]string{}
	for _, id := range agents {
		principals[id] = gate.Allow{Actions: []gate.Kind{resetKind}}
		owners[id] = nil
		readTools[id] = []string{getWidgetTool}
	}
	owners[agents[0]] = []string{stuckKind}

	gateStore, taskStore, reportStore := postgres.NewGateStore(pool), postgres.NewTaskStore(pool), postgres.NewReportStore(pool)
	g, err := gate.New(gateStore, clk, gate.Config{Actions: []gate.ActionKind{resetAction{w: w}}, Principals: principals})
	if err != nil {
		return nil, err
	}
	rt, err := router.New(taskStore, w, clk, router.Registry{Owners: owners}, 0)
	if err != nil {
		return nil, err
	}
	reports := report.New(taskStore, reportStore, clk)

	mcpHandler, err := mcpapi.New(mcpapi.Deps{Gate: g, Router: rt, Reports: reports, Ledger: g}, mcpapi.Config{Extra: []mcpapi.Tool{getWidget(w)}, Allow: readTools})
	if err != nil {
		return nil, err
	}
	require := auth.Require(tokens)
	mux := http.NewServeMux()
	mux.Handle("/v1/", require(httpapi.New(httpapi.Deps{Gate: g, Reports: reports})))
	mux.Handle("/mcp", require(mcpHandler))
	return mux, nil
}
