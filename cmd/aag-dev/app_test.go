package main

import (
	"testing"
	"time"

	"github.com/ljammula/agent-approval-gate/internal/spectest"
)

func TestSpecMatchesModuleAgent(t *testing.T) {
	spectest.AssertMatches(t, "../../examples/minimal/agents/widget_reset/spec.yaml", widgetModule(fixedNow{time.Unix(0, 0)}).Agents[0])
}

type fixedNow struct{ t time.Time }

func (f fixedNow) Now() time.Time { return f.t }
