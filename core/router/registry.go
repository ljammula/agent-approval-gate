package router

import (
	"fmt"
	"maps"
	"slices"
	"time"
)

// Registry says which agent owns which kinds and which kinds are scheduled.
type Registry struct {
	// Owners maps an agent to the kinds it owns, in the sequence it claims them.
	Owners map[string][]string
	// Scheduled maps a kind to the length of its period. The kind's owner gets one task for each
	// period that ended; a scheduled kind nobody owns makes no task.
	Scheduled map[string]time.Duration
}

// validate rejects a kind with two owners and a scheduled kind with a period that is not positive.
func (r Registry) validate() error {
	owner := map[string]string{}
	for _, agent := range slices.Sorted(maps.Keys(r.Owners)) {
		for _, kind := range r.Owners[agent] {
			if prev, taken := owner[kind]; taken {
				return fmt.Errorf("kind %q has two owners: %q and %q", kind, prev, agent)
			}
			owner[kind] = agent
		}
	}
	for kind, period := range r.Scheduled {
		if period <= 0 {
			return fmt.Errorf("scheduled kind %q needs a positive period, got %s", kind, period)
		}
	}
	return nil
}
