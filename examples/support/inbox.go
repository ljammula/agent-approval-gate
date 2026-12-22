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
	claim filedClaim
	text  string
}

// msgKey is the idempotency key: a struct, so ("a", "b/c") and ("a/b", "c") are different keys.
type msgKey struct{ principal, messageID string }

// Inbox files the requests an outside agent sends over A2A as tickets, one ticket for each
// request, and finds them again for the principal that filed them. It keeps its filings in memory,
// as the simulator keeps its tickets: a restart forgets both.
type Inbox struct {
	tickets Tickets
	intake  Intake
	clock   gate.Clock

	mu      sync.Mutex
	ledger  a2aapi.Ledger
	byTask  map[uuid.UUID]filing
	byMsg   map[msgKey]uuid.UUID
	pending map[string][]uuid.UUID // principal id -> filings that were live when last counted
}

var _ a2aapi.Inbox = (*Inbox)(nil)

// NewInbox returns an inbox that reads orders and tickets through t and opens tickets through in.
func NewInbox(t Tickets, in Intake, clk gate.Clock) *Inbox {
	return &Inbox{tickets: t, intake: in, clock: clk, byTask: map[uuid.UUID]filing{}, byMsg: map[msgKey]uuid.UUID{}, pending: map[string][]uuid.UUID{}}
}

// BindLedger gives the inbox the gate's ledger. Until it is bound, File refuses: the inbox cannot
// count a principal's live filings without it.
func (in *Inbox) BindLedger(l a2aapi.Ledger) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.ledger = l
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
	if id, ok := in.byMsg[msgKey{by.ID, r.MessageID}]; ok {
		return in.replay(id, claim, r.Text)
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

// replay answers a repeated message id: the old task when the request is the same, an error when
// the id is reused for another. Callers hold mu.
func (in *Inbox) replay(id uuid.UUID, claim filedClaim, text string) (a2aapi.Filed, error) {
	old := in.byTask[id]
	if old.claim != claim || old.text != text {
		return a2aapi.Filed{}, refuse("messageId reused with different data")
	}
	again := old.filed
	again.Replay = true
	return again, nil
}

// checkRoom refuses a principal that already holds MaxOpenFilings live filings: tickets that are
// still open and whose proposal can still be made or paid. That is a filing with no ledger row yet,
// or whose deciding row (see a2aapi.Decisive) is pending. One whose deciding row is final, however it
// ended, stops counting: Proposed refuses it a second proposal. Callers hold mu.
func (in *Inbox) checkRoom(ctx context.Context, principal string) error {
	if in.ledger == nil {
		return errors.New("inbox has no ledger")
	}
	var still []uuid.UUID
	for _, id := range in.pending[principal] {
		f := in.byTask[id].filed
		t, err := in.tickets.Get(ctx, f.Subject.ID)
		if err != nil {
			return err
		}
		deciding, err := a2aapi.Decisive(ctx, in.ledger, f.Subject, f.At)
		if err != nil {
			return err
		}
		if t.Status == "open" && (deciding == nil || deciding.Status == gate.StatusPending) {
			still = append(still, id)
		}
	}
	in.pending[principal] = still
	if len(still) >= MaxOpenFilings {
		return a2aapi.ErrBusy
	}
	return nil
}

// Proposed says whether a filed ticket already had its proposal: a filing gets one, and its first
// outcome stands, so the ticket is not offered to the agent again and the gate refuses another
// proposal on it. A ticket staff opened is never proposed in this sense: it may be proposed again
// after an expiry. A nil inbox, which an app without A2A has, says false.
func (in *Inbox) Proposed(ctx context.Context, t Ticket) (bool, error) {
	if in == nil || t.FiledBy == "" {
		return false, nil
	}
	in.mu.Lock()
	l := in.ledger
	in.mu.Unlock()
	if l == nil {
		return false, errors.New("inbox has no ledger")
	}
	deciding, err := a2aapi.Decisive(ctx, l, gate.Subject{Kind: TicketKind, ID: t.ID}, t.OpenedAt)
	return deciding != nil, err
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
	in.byTask[filed.TaskID] = filing{by: by.ID, filed: filed, claim: c, text: r.Text}
	in.byMsg[msgKey{by.ID, r.MessageID}] = filed.TaskID
	in.pending[by.ID] = append(in.pending[by.ID], filed.TaskID)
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
