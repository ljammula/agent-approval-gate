package main

import (
	"log"
	"os"

	"github.com/ljammula/agent-approval-gate/core/auth"

	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/telemetry"
)

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

// run keeps the deferred telemetry flush ahead of the exit in main.
func run() error {
	defer telemetry.Start("aag-dev")()
	return app.Main("aag-dev", func(clk gate.Clock) (app.Module, error) { return widgetModule(clk), nil })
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
