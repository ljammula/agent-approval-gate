package main

import (
	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/examples/support"
	"github.com/ljammula/agent-approval-gate/examples/support/sim"
	"github.com/ljammula/agent-approval-gate/telemetry"
)

func main() {
	defer telemetry.Start("support-server")()
	app.Main("support-server", func(clk gate.Clock) (app.Module, error) {
		s := sim.New(clk)
		s.Seed()
		return support.Module(s, clk), nil
	})
}
