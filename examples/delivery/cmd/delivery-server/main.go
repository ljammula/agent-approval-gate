package main

import (
	"errors"
	"flag"
	"log"
	"os"

	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/gate"
	delivery "github.com/ljammula/agent-approval-gate/examples/delivery"
	"github.com/ljammula/agent-approval-gate/examples/delivery/sim"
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
	briefEvery := flag.Duration("brief-every", delivery.BriefEvery, "period of the scheduled daily_brief task; shorten it for a demo")
	defer telemetry.Start("delivery-server")()
	return app.Main("delivery-server", func(clk gate.Clock) (app.Module, error) {
		s := sim.New(clk)
		s.Seed()
		if *briefEvery <= 0 {
			return app.Module{}, errors.New("-brief-every must be positive")
		}
		m := delivery.Module(s, clk)
		m.Scheduled[delivery.BriefKind] = *briefEvery
		return m, nil
	})
}
