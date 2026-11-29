package main

import (
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

var demoWidgets = []string{"w1", "w3"}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }
func widgetModule(clk gate.Clock) app.Module {
	w := newWidgets(clk.Now(), demoWidgets...)
	return app.Module{Actions: []gate.ActionKind{resetAction{w: w}}, Alerts: w, Tools: []mcpapi.Tool{getWidget(w)}, Agents: []app.Agent{{ID: "a1", Owns: []string{stuckKind}, Kinds: []gate.Kind{resetKind}, Tools: []string{getWidgetTool}}}}
}
func newApp(pool *pgxpool.Pool, tokens *auth.DevTokens, clk systemClock) (http.Handler, error) {
	return app.Handler(pool, tokens, clk, widgetModule(clk), tokens)
}

// buildApp is newApp that also returns the outcome sweep, on any clock.
func buildApp(pool *pgxpool.Pool, tokens *auth.DevTokens, clk gate.Clock) (*app.App, error) {
	return app.Build(pool, tokens, clk, widgetModule(clk), tokens)
}
