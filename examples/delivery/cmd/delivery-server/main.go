package main

import (
	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/gate"
	delivery "github.com/ljammula/agent-approval-gate/examples/delivery"
	"github.com/ljammula/agent-approval-gate/examples/delivery/sim"
)

func main() {
	app.Main("delivery-server", func(clk gate.Clock) (app.Module, error) {
		s := sim.New(clk)
		s.Seed()
		return delivery.Module(s, clk), nil
	})
}
