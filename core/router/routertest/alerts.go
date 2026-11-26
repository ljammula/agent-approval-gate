package routertest

import (
	"context"
	"sync"

	"github.com/ljammula/agent-approval-gate/core/router"
)

// FakeAlerts is a router.Alerts that lists what the test sets.
type FakeAlerts struct {
	mu     sync.Mutex
	alerts []router.AlertRef
	err    error
}

// NewFakeAlerts lists alerts, in that sequence.
func NewFakeAlerts(alerts ...router.AlertRef) *FakeAlerts { return &FakeAlerts{alerts: alerts} }

// Set replaces the open alerts.
func (f *FakeAlerts) Set(alerts ...router.AlertRef) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.alerts = alerts
}

// Fail makes Open return err; nil makes it work again.
func (f *FakeAlerts) Fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *FakeAlerts) Open(context.Context) ([]router.AlertRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return append([]router.AlertRef(nil), f.alerts...), nil
}
