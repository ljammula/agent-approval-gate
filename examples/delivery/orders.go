package delivery

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is what a Reads or Orders implementation returns for an id it does not hold.
var ErrNotFound = errors.New("not found")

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

type CourierStatus struct {
	CourierID       string
	State           string
	LastSeenMinutes int
	ActiveOrders    int
}
type StoreStatus struct {
	OrderID, StoreState, PrepState string
}

// Reads is the read-only business port used by the tools; it has no way to change an order.
type Reads interface {
	Get(context.Context, string) (Order, error)
	Timeline(context.Context, string) ([]TimelineEntry, error)
	Candidates(context.Context, string) ([]Candidate, error)
	CourierStatus(context.Context, string) (CourierStatus, error)
	StoreStatus(ctx context.Context, orderID string) (StoreStatus, error)
}

// Orders is the business port used by delivery rules: the reads plus the writes and the active list.
type Orders interface {
	Reads
	Assign(context.Context, string, string, string, string) bool
	Unassign(context.Context, string, string, string) bool
	Cancel(context.Context, string, string, string) bool
	Active(context.Context) ([]Order, error)
}
