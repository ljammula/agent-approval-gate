package gate

import "time"

// NoCompleteWait makes the retries of a failed Complete immediate.
func (g *Gate) NoCompleteWait() { g.completeBackoff = []time.Duration{0} }
