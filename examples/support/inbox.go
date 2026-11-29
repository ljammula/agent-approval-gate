package support

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/api/a2aapi"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

// Limits on what an outside party may file.
const (
	// MaxOpenFilings is how many open tickets one outside principal may hold at once. It keeps a
	// flood from spending the agent's hourly task budget.
	MaxOpenFilings = 5
	// MaxFiledCents bounds the amount an outside party may ask for. The refund ceiling and the
	// order's balance bound what can be proposed; a person decides.
	MaxFiledCents = 1_000_000
	// FiledPriority is the alert priority of an outside filing: below the 5 of a ticket staff opened.
	FiledPriority = 4
	maxOrderIDLen = 32
)

// Intake is what the inbox needs of the business to open a ticket. The simulator implements it.
type Intake interface {
	// Add stores a new open ticket. It fails when the ticket exists or its order is unknown.
	Add(ctx context.Context, t Ticket) error
}

// filing is what the inbox keeps about one request: who filed it, and the ticket it became.
type filing struct {
	by    string
	filed a2aapi.Filed
}

// Inbox files the requests an outside agent sends over A2A as tickets, one ticket for each
// request, and finds them again for the principal that filed them. It keeps its filings in memory,
// as the simulator keeps its tickets: a restart forgets both.
type Inbox struct {
	tickets Tickets
	intake  Intake
	clock   gate.Clock

	mu      sync.Mutex
	byTask  map[uuid.UUID]filing
	byMsg   map[string]uuid.UUID
	pending map[string][]string // principal id -> tickets it filed that were open when last counted
}

var _ a2aapi.Inbox = (*Inbox)(nil)

// NewInbox returns an inbox that reads orders and tickets through t and opens tickets through in.
func NewInbox(t Tickets, in Intake, clk gate.Clock) *Inbox {
	return &Inbox{tickets: t, intake: in, clock: clk, byTask: map[uuid.UUID]filing{}, byMsg: map[string]uuid.UUID{}, pending: map[string][]string{}}
}

// filedClaim is the coded data of a request, checked.
type filedClaim struct {
	orderID, claimCode string
	amountCents        int
}

// File opens a ticket from the request. The ticket id is the subject, so every filing has a
// subject of its own. It is idempotent on (principal, message id). An order that is not bound to
// the caller is answered as not found, like one that does not exist.
func (in *Inbox) File(ctx context.Context, by gate.Principal, r a2aapi.Request) (a2aapi.Filed, error) {
	claim, err := readClaim(r.Data)
	if err != nil {
		return a2aapi.Filed{}, err
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if id, ok := in.byMsg[by.ID+"/"+r.MessageID]; ok {
		again := in.byTask[id].filed
		again.Replay = true
		return again, nil
	}
	order, err := in.tickets.Order(ctx, claim.orderID)
	switch {
	case errors.Is(err, ErrNotFound) || (err == nil && order.Channel != by.ID):
		return a2aapi.Filed{}, a2aapi.ErrTaskNotFound
	case err != nil:
		return a2aapi.Filed{}, err
	}
	if err := in.checkRoom(ctx, by.ID); err != nil {
		return a2aapi.Filed{}, err
	}
	return in.open(ctx, by, r, claim)
}

// checkRoom refuses a principal that already holds MaxOpenFilings open tickets. A ticket that is
// no longer open stops counting. Callers hold mu.
func (in *Inbox) checkRoom(ctx context.Context, principal string) error {
	var still []string
	for _, id := range in.pending[principal] {
		t, err := in.tickets.Get(ctx, id)
		if err != nil {
			return err
		}
		if t.Status == "open" {
			still = append(still, id)
		}
	}
	in.pending[principal] = still
	if len(still) >= MaxOpenFilings {
		return a2aapi.ErrBusy
	}
	return nil
}

// open stores the ticket and remembers the filing. Callers hold mu.
func (in *Inbox) open(ctx context.Context, by gate.Principal, r a2aapi.Request, c filedClaim) (a2aapi.Filed, error) {
	now := in.clock.Now()
	ticketID := "t-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	t := Ticket{ID: ticketID, Status: "open", Category: "refund", ClaimCode: c.claimCode, RequestedCents: c.amountCents, OrderID: c.orderID, OpenedAt: now, Body: r.Text, FiledBy: by.ID}
	if err := in.intake.Add(ctx, t); err != nil {
		return a2aapi.Filed{}, err
	}
	filed := a2aapi.Filed{TaskID: uuid.New(), Subject: gate.Subject{Kind: TicketKind, ID: ticketID}, At: now}
	in.byTask[filed.TaskID] = filing{by: by.ID, filed: filed}
	in.byMsg[by.ID+"/"+r.MessageID] = filed.TaskID
	in.pending[by.ID] = append(in.pending[by.ID], ticketID)
	return filed, nil
}

// Find returns the request by filed with that task id. Another principal's task and an unknown
// one look alike.
func (in *Inbox) Find(_ context.Context, by gate.Principal, taskID uuid.UUID) (a2aapi.Filed, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	f, ok := in.byTask[taskID]
	if !ok || f.by != by.ID {
		return a2aapi.Filed{}, a2aapi.ErrTaskNotFound
	}
	return f.filed, nil
}

// readClaim checks the data part: exactly order_id, claim_code and amount_cents, with a known
// claim code and an integer amount in bounds. Free text has no place in it.
func readClaim(data map[string]any) (filedClaim, error) {
	if len(data) != 3 {
		return filedClaim{}, refuse("the data must hold exactly order_id, claim_code and amount_cents")
	}
	order, ok := data["order_id"].(string)
	if !ok || !validOrderID(order) {
		return filedClaim{}, refuse("order_id must be an order id of 1 to %d letters, digits and hyphens", maxOrderIDLen)
	}
	code, ok := data["claim_code"].(string)
	if !ok || !claimCodes[code] {
		return filedClaim{}, refuse("claim_code must be damaged_item, not_delivered, wrong_item, changed_mind or other")
	}
	cents, ok := integral(data["amount_cents"])
	if !ok || cents < 1 || cents > MaxFiledCents {
		return filedClaim{}, refuse("amount_cents must be an integer from 1 to %d", MaxFiledCents)
	}
	return filedClaim{orderID: order, claimCode: code, amountCents: cents}, nil
}

func validOrderID(s string) bool {
	if s == "" || len(s) > maxOrderIDLen {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func refuse(format string, args ...any) error {
	return &a2aapi.ClientError{Msg: fmt.Sprintf(format, args...)}
}
