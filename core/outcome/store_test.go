package outcome_test

import (
	"testing"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/gate/gatetest"
	"github.com/ljammula/agent-approval-gate/core/outcome"
	"github.com/ljammula/agent-approval-gate/core/outcome/memstore"
	"github.com/ljammula/agent-approval-gate/core/outcome/outcometest"
)

func TestMemStoreMeetsContract(t *testing.T) {
	outcometest.RunStoreContract(t, func(t *testing.T) (outcome.Store, gate.Store) {
		g := gatetest.NewMemStore()
		return memstore.New(g), g
	})
}
