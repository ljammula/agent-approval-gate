package sim

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/ljammula/agent-approval-gate/examples/support"
)

var ErrNotFound = support.ErrNotFound

type Clock interface{ Now() time.Time }
type record struct {
	ticket                support.Ticket
	refunds               []support.RefundRecord
	refundsByKey          map[string]bool
	queue, handoffDecider string
}

// Simulator holds tickets and the orders they are about. Several tickets may be about one order,
// and what is refunded on the order counts against all of them.
type Simulator struct {
	mu     sync.Mutex
	clock  Clock
	rows   map[string]record
	orders map[string]support.Order
}

func New(clk Clock) *Simulator {
	return &Simulator{clock: clk, rows: map[string]record{}, orders: map[string]support.Order{}}
}

var _ support.Intake = (*Simulator)(nil)

// AddOrder stores an order, replacing one with the same id.
func (s *Simulator) AddOrder(o support.Order) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.orders[o.ID] = o
}

// Add stores a new open ticket about a known order. It is the support.Intake of the A2A inbox.
func (s *Simulator) Add(_ context.Context, t support.Ticket) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.rows[t.ID]; dup {
		return errors.New("ticket exists")
	}
	if _, ok := s.orders[t.OrderID]; !ok {
		return ErrNotFound
	}
	s.rows[t.ID] = record{ticket: t, refunds: []support.RefundRecord{}, refundsByKey: map[string]bool{}}
	return nil
}

// orderRefunds lists every refund on the order, whichever ticket it was paid under. Callers hold mu.
func (s *Simulator) orderRefunds(orderID string) []support.RefundRecord {
	out := []support.RefundRecord{}
	for _, r := range s.rows {
		if r.ticket.OrderID == orderID {
			out = append(out, r.refunds...)
		}
	}
	return out
}
func (s *Simulator) Get(_ context.Context, id string) (support.Ticket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rows[id]
	if !ok {
		return support.Ticket{}, ErrNotFound
	}
	return r.ticket, nil
}
func (s *Simulator) Order(_ context.Context, id string) (support.Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o, ok := s.orders[id]; ok {
		return o, nil
	}
	return support.Order{}, ErrNotFound
}
func (s *Simulator) Refunds(_ context.Context, id string) ([]support.RefundRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rows[id]
	if !ok {
		return nil, ErrNotFound
	}
	return s.orderRefunds(r.ticket.OrderID), nil
}
func (s *Simulator) Open(_ context.Context) ([]support.Ticket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []support.Ticket{}
	for _, r := range s.rows {
		if r.ticket.Status == "open" {
			out = append(out, r.ticket)
		}
	}
	return out, nil
}
func (s *Simulator) Refund(_ context.Context, id, status string, seenRefunded, amount int, reason, key, decider string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rows[id]
	if !ok {
		return false
	}
	if r.refundsByKey[key] {
		return true
	}
	total := 0
	for _, v := range s.orderRefunds(r.ticket.OrderID) {
		total += v.AmountCents
	}
	if r.ticket.Status != status || r.ticket.Status != "open" || total != seenRefunded || amount < 1 || total+amount > s.orders[r.ticket.OrderID].PaidCents {
		return false
	}
	r.refunds = append(r.refunds, support.RefundRecord{AmountCents: amount, ReasonCode: reason, At: s.clock.Now(), Decider: decider, PaymentReference: "CANARY-PII-card-" + id})
	r.refundsByKey[key] = true
	r.ticket.Status = "resolved"
	s.rows[id] = r
	return true
}
func (s *Simulator) Handoff(_ context.Context, id, status, queue, decider string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rows[id]
	if !ok || r.ticket.Status != status || status != "open" {
		return false
	}
	r.ticket.Status = "with_human"
	r.queue = queue
	r.handoffDecider = decider
	s.rows[id] = r
	return true
}
func (s *Simulator) Queue(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rows[id].queue
}

// Resolve is the simulator's stand-in for the human team finishing a handed-off ticket: nothing in
// the gate's actions leaves with_human, so a goal that waits for resolution needs it. It reports
// whether the ticket was with a human.
func (s *Simulator) Resolve(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rows[id]
	if !ok || r.ticket.Status != "with_human" {
		return false
	}
	r.ticket.Status = "resolved"
	s.rows[id] = r
	return true
}
