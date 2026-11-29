package postgres_test

import (
	"testing"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
	"github.com/ljammula/agent-approval-gate/core/outcome/outcometest"
	"github.com/ljammula/agent-approval-gate/core/store/postgres"
	"github.com/ljammula/agent-approval-gate/core/store/postgres/dbtest"
)

func TestOutcomeStoreMeetsContract(t *testing.T) {
	outcometest.RunStoreContract(t, func(t *testing.T) (outcome.Store, gate.Store) {
		pool := dbtest.NewPool(t)
		return postgres.NewOutcomeStore(pool), postgres.NewGateStore(pool)
	})
}

func TestTwoSweepersSettleOnce(t *testing.T) {
	pool := dbtest.NewPool(t)
	outcometest.CheckConcurrentSweeps(t, postgres.NewOutcomeStore(pool), postgres.NewGateStore(pool))
}
