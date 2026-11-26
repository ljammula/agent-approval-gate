package delivery

import (
	"context"
	"time"
)

type Order struct {
	ID, Status, CourierID, Zone       string
	PlacedAt, PromisedBy, StatusSince time.Time
}
type TimelineEntry struct {
	Status     string    `json:"status"`
	At         time.Time `json:"at"`
	ReasonCode string    `json:"reason_code"`
}
type Candidate struct {
	CourierID    string  `json:"courier_id"`
	DistanceKM   float64 `json:"distance_km"`
	ActiveOrders int     `json:"active_orders"`
}

// Orders is the business port used by delivery rules and tools.
type Orders interface {
	Get(context.Context, string) (Order, error)
	Timeline(context.Context, string) ([]TimelineEntry, error)
	Candidates(context.Context, string) ([]Candidate, error)
	Assign(context.Context, string, string, string, string) bool
	Unassign(context.Context, string, string, string) bool
	Cancel(context.Context, string, string, string) bool
	Active(context.Context) ([]Order, error)
}
