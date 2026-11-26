// Package gatetest holds the fakes and the store contract the gate's tests share.
package gatetest

import (
	"sync"
	"time"
)

// FixedClock is a gate.Clock that stands still until Advance moves it.
type FixedClock struct {
	mu  sync.Mutex
	now time.Time
}

// NewFixedClock returns a clock showing now.
func NewFixedClock(now time.Time) *FixedClock { return &FixedClock{now: now} }

// Now is the clock's time.
func (c *FixedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the clock forward by d.
func (c *FixedClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}
