package main

import (
	"log"
	"os"

	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/examples/support"
	"github.com/ljammula/agent-approval-gate/examples/support/sim"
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
	defer telemetry.Start("support-server")()
	return app.Main("support-server", func(clk gate.Clock) (app.Module, error) {
		s := sim.New(clk)
		s.Seed()
		return support.Module(s, clk), nil
	})
}
