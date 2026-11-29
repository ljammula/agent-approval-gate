package support

import (
	"context"
	"errors"
	"time"
)

const TicketKind = "ticket"

type Ticket struct {
	ID, Status, Category, ClaimCode                                 string
	RequestedCents                                                  int
	OrderID                                                         string
	OpenedAt                                                        time.Time
	Body, CustomerName, CustomerEmail, CustomerPhone, CardReference string
	// FiledBy is the outside principal that filed the ticket over A2A; empty for a ticket staff opened.
	FiledBy string
}
type Order struct {
	ID, Status string
	// Channel says who the order is bound to: "storefront" for the shop's own customers, or the id of
	// the partner that sold it. An outside principal may file only against its own channel.
	Channel                      string
	PaidCents                    int
	DeliveredAt                  time.Time
	Address, Items, CustomerName string
}
type RefundRecord struct {
	AmountCents               int       `json:"amount_cents"`
	ReasonCode                string    `json:"reason_code"`
	At                        time.Time `json:"at"`
	Decider, PaymentReference string
}

// ErrNotFound is what a Tickets store returns for an unknown ticket or order.
var ErrNotFound = errors.New("ticket or order not found")

// Tickets is the support business port used by rules, alerts, and tools.
type Tickets interface {
	Get(context.Context, string) (Ticket, error)
	Order(context.Context, string) (Order, error)
	Refunds(context.Context, string) ([]RefundRecord, error)
	Refund(context.Context, string, string, int, int, string, string, string) bool
	Handoff(context.Context, string, string, string, string) bool
	Open(context.Context) ([]Ticket, error)
}
