package sim

import (
	"context"
	"sort"
	"sync"
	"time"

	delivery "github.com/ljammula/agent-approval-gate/examples/delivery"
)

var ErrNotFound = delivery.ErrNotFound

type Clock interface{ Now() time.Time }
type customer struct{ name, phone, address, note string }
type courier struct {
	id                    string
	name, phone, location string
	distance              float64
	active                int
	state                 string
	lastSeen              time.Time
}
type record struct {
	order    delivery.Order
	timeline []delivery.TimelineEntry
	customer customer
	store    store
}
type store struct{ state, prep string }

// Simulator holds the demo business state in memory.
type Simulator struct {
	mu       sync.Mutex
	clock    Clock
	orders   map[string]record
	couriers map[string]courier
}

func New(clk Clock) *Simulator {
	return &Simulator{clock: clk, orders: map[string]record{}, couriers: map[string]courier{}}
}

func (s *Simulator) Get(_ context.Context, id string) (delivery.Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.orders[id]
	if !ok {
		return delivery.Order{}, ErrNotFound
	}
	return r.order, nil
}
func (s *Simulator) Timeline(_ context.Context, id string) ([]delivery.TimelineEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.orders[id]
	if !ok {
		return nil, ErrNotFound
	}
	return append([]delivery.TimelineEntry(nil), r.timeline...), nil
}
func (s *Simulator) Candidates(_ context.Context, id string) ([]delivery.Candidate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != "" {
		if _, ok := s.orders[id]; !ok {
			return nil, ErrNotFound
		}
	}
	out := make([]delivery.Candidate, 0, len(s.couriers))
	for _, c := range s.couriers {
		out = append(out, delivery.Candidate{CourierID: c.id, DistanceKM: c.distance, ActiveOrders: c.active})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DistanceKM < out[j].DistanceKM })
	if len(out) > 5 {
		out = out[:5]
	}
	return out, nil
}
func (s *Simulator) CourierStatus(_ context.Context, id string) (delivery.CourierStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.couriers[id]
	if !ok {
		return delivery.CourierStatus{}, ErrNotFound
	}
	state, minutes := c.state, 0
	if c.lastSeen.IsZero() {
		state = "other"
	} else if m := int(s.clock.Now().Sub(c.lastSeen) / time.Minute); m > 0 {
		minutes = m
	}
	return delivery.CourierStatus{CourierID: c.id, State: state, LastSeenMinutes: minutes, ActiveOrders: c.active}, nil
}
func (s *Simulator) StoreStatus(_ context.Context, orderID string) (delivery.StoreStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.orders[orderID]
	if !ok {
		return delivery.StoreStatus{}, ErrNotFound
	}
	return delivery.StoreStatus{OrderID: orderID, StoreState: r.store.state, PrepState: r.store.prep}, nil
}
func (s *Simulator) Active(_ context.Context) ([]delivery.Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []delivery.Order{}
	for _, r := range s.orders {
		if r.order.Status != "delivered" && r.order.Status != "cancelled" {
			out = append(out, r.order)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
func (s *Simulator) Assign(_ context.Context, id, status, courierID, newCourier string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.orders[id]
	if !ok || r.order.Status != status || r.order.CourierID != courierID {
		return false
	}
	if _, ok := s.couriers[newCourier]; !ok {
		return false
	}
	return s.changeLocked(id, r, "assigned", newCourier, "courier_assigned")
}
func (s *Simulator) Unassign(_ context.Context, id, status, courierID string) bool {
	return s.change(id, status, courierID, "ready", "", "courier_unassigned")
}
func (s *Simulator) Cancel(_ context.Context, id, status, courierID string) bool {
	return s.change(id, status, courierID, "cancelled", courierID, "order_cancelled")
}
func (s *Simulator) change(id, status, courierID, next, nextCourier, reason string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.orders[id]
	if !ok || r.order.Status != status || r.order.CourierID != courierID {
		return false
	}
	return s.changeLocked(id, r, next, nextCourier, reason)
}

func (s *Simulator) changeLocked(id string, r record, next, nextCourier, reason string) bool {
	now := s.clock.Now()
	r.order.Status = next
	r.order.CourierID = nextCourier
	r.order.StatusSince = now
	r.timeline = append(r.timeline, delivery.TimelineEntry{Status: next, At: now, ReasonCode: reason})
	s.orders[id] = r
	return true
}
