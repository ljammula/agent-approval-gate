package sim

import (
	"context"
	"sync"
	"time"

	"github.com/ljammula/agent-approval-gate/examples/support"
)

var ErrNotFound = support.ErrNotFound

type Clock interface{ Now() time.Time }
type record struct {
	ticket                support.Ticket
	order                 support.Order
	refunds               []support.RefundRecord
	refundsByKey          map[string]bool
	queue, handoffDecider string
}
type Simulator struct {
	mu    sync.Mutex
	clock Clock
	rows  map[string]record
}

func New(clk Clock) *Simulator { return &Simulator{clock: clk, rows: map[string]record{}} }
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
	for _, r := range s.rows {
		if r.order.ID == id {
			return r.order, nil
		}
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
	return append([]support.RefundRecord(nil), r.refunds...), nil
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
	for _, v := range r.refunds {
		total += v.AmountCents
	}
	if r.ticket.Status != status || r.ticket.Status != "open" || total != seenRefunded || amount < 1 || total+amount > r.order.PaidCents {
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
