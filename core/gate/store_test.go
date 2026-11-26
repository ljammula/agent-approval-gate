package gate_test

import (
	"testing"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
)

func TestMemStoreMeetsContract(t *testing.T) {
	gatetest.RunStoreContract(t, func(*testing.T) gate.Store { return gatetest.NewMemStore() })
}
