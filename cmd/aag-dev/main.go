package main

import (
	"os"

	"github.com/ljammula/agent-approval-gate/core/auth"

	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/telemetry"
)

func main() {
	defer telemetry.Start("aag-dev")()
	app.Main("aag-dev", func(clk gate.Clock) (app.Module, error) { return widgetModule(clk), nil })
}
func isLoopbackAddr(addr string) bool { return app.LoopbackAddr(addr) }
func loadTokens(path string) (*auth.DevTokens, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return auth.ParseDevTokens(f)
}
