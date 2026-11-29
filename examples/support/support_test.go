package support_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ljammula/agent-approval-gate/core/app"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/router"
	"github.com/ljammula/agent-approval-gate/core/router/routertest"
	"github.com/ljammula/agent-approval-gate/core/store/postgres/dbtest"
	"github.com/ljammula/agent-approval-gate/examples/support"
	"github.com/ljammula/agent-approval-gate/examples/support/sim"
	"github.com/ljammula/agent-approval-gate/internal/spectest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fixedClock struct{ now time.Time }

func (c *fixedClock) Now() time.Time { return c.now }
func rig() (*sim.Simulator, *fixedClock) {
	c := &fixedClock{time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}
	s := sim.New(c)
	s.Seed()
	return s, c
}
func tokens(t *testing.T) *auth.DevTokens {
	t.Helper()
	v, e := auth.ParseDevTokens(strings.NewReader(`{"tokens":[{"token":"abcdefghijklmnopqrstuvwxyz012345","id":"ticket-triage","role":"agent"},{"token":"0123456789abcdefghijklmnopqrstuvwxyz","id":"support-1","role":"person"}]}`))
	if e != nil {
		t.Fatal(e)
	}
	return v
}

func TestSupportModuleAndMissingAgentToken(t *testing.T) {
	pool := dbtest.NewPool(t)
	s, c := rig()
	tok := tokens(t)
	if _, err := app.Handler(pool, tok, c, support.Module(s, c), tok); err != nil {
		t.Fatal(err)
	}
	missing, _ := auth.ParseDevTokens(strings.NewReader(`{"tokens":[{"token":"abcdefghijklmnopqrstuvwxyz012345","id":"other-agent","role":"agent"}]}`))
	if _, err := app.Handler(pool, missing, c, support.Module(s, c), missing); err == nil || !strings.Contains(err.Error(), support.AgentID) {
		t.Fatalf("missing agent token error = %v", err)
	}
}

func TestCategoryRoutesToAlertKind(t *testing.T) {
	seed, c := rig()
	seedRows, err := support.Alerts(seed, c).Open(context.Background())
	if err != nil || len(seedRows) != 1 || seedRows[0].Kind != "refund_request" || seedRows[0].Subject.ID != "t-2001" {
		t.Fatalf("seed alerts=%+v err=%v", seedRows, err)
	}
	fake := alertTickets{rows: []support.Ticket{{ID: "t-2001", Status: "open", Category: "refund", OpenedAt: c.now.Add(-time.Minute)}, {ID: "t-2007", Status: "open", Category: "speak_to_person", OpenedAt: c.now}, {ID: "t-2004", Status: "closed", Category: "other", OpenedAt: c.now}}}
	rows, err := support.Alerts(fake, c).Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Kind != "refund_request" || rows[1].Kind != "needs_person" {
		t.Fatalf("category alerts=%+v", rows)
	}
	store := routertest.NewMemTaskStore()
	r, err := router.New(store, support.Alerts(fake, c), c, router.Registry{Owners: map[string][]string{support.AgentID: {"needs_person", "refund_request"}}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	task, err := r.Claim(context.Background(), gate.Principal{ID: support.AgentID, Role: gate.RoleAgent}, support.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	if task == nil || task.Kind != "needs_person" || task.Subject.ID != "t-2007" {
		t.Fatalf("claimed=%+v, want highest priority needs_person", task)
	}
}

type alertTickets struct {
	support.Tickets
	rows []support.Ticket
}

func (f alertTickets) Open(context.Context) ([]support.Ticket, error) { return f.rows, nil }

func TestActionChecks(t *testing.T) {
	expect := map[string]string{"status": "open", "paid_cents": "4200", "refunded_cents": "0"}
	base := gate.Proposal{Subject: gate.Subject{Kind: "ticket", ID: "t-2001"}, Evidence: []string{"get_ticket showed damaged_item", "policy:RP-03"}, Expect: expect, Args: map[string]any{"amount_cents": float64(1800), "reason_code": "damaged_item"}}
	refund := support.Module(nil, nil).Actions[0]
	cases := []struct {
		name string
		p    gate.Proposal
		want bool
	}{{"valid", base, true}, {"non-open", func() gate.Proposal {
		p := base
		p.Expect = map[string]string{"status": "resolved", "paid_cents": "4200", "refunded_cents": "0"}
		return p
	}(), false}, {"missing expect", func() gate.Proposal {
		p := base
		p.Expect = map[string]string{"status": "open", "paid_cents": "4200"}
		return p
	}(), false}, {"extra expect", func() gate.Proposal {
		p := base
		p.Expect = map[string]string{"status": "open", "paid_cents": "4200", "refunded_cents": "0", "x": "y"}
		return p
	}(), false}, {"fraction", func() gate.Proposal {
		p := base
		p.Args = map[string]any{"amount_cents": 1.2, "reason_code": "damaged_item"}
		return p
	}(), false}, {"zero", func() gate.Proposal {
		p := base
		p.Args = map[string]any{"amount_cents": 0, "reason_code": "damaged_item"}
		return p
	}(), false}, {"ceiling", func() gate.Proposal {
		p := base
		p.Args = map[string]any{"amount_cents": 20001, "reason_code": "damaged_item"}
		return p
	}(), false}, {"over auto limit", func() gate.Proposal {
		p := base
		p.Expect = map[string]string{"status": "open", "paid_cents": "20000", "refunded_cents": "0"}
		p.Args = map[string]any{"amount_cents": 15000, "reason_code": "damaged_item"}
		return p
	}(), false}, {"changed mind", func() gate.Proposal {
		p := base
		p.Args = map[string]any{"amount_cents": 1800, "reason_code": "changed_mind"}
		return p
	}(), false}, {"balance", func() gate.Proposal {
		p := base
		p.Args = map[string]any{"amount_cents": 4201, "reason_code": "damaged_item"}
		return p
	}(), false}, {"bad reason", func() gate.Proposal {
		p := base
		p.Args = map[string]any{"amount_cents": 100, "reason_code": "made_up"}
		return p
	}(), false}, {"extra arg", func() gate.Proposal {
		p := base
		p.Args = map[string]any{"amount_cents": 100, "reason_code": "other", "x": 1}
		return p
	}(), false}, {"missing arg", func() gate.Proposal { p := base; p.Args = map[string]any{"amount_cents": 100}; return p }(), false}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := refund.Check(tc.p) == ""
			if got != tc.want {
				t.Fatalf("Check=%v want %v", got, tc.want)
			}
		})
	}
	handoff := support.Module(nil, nil).Actions[1]
	for _, p := range []gate.Proposal{
		{Subject: base.Subject, Expect: expect, Args: map[string]any{"queue": "other"}},
		{Subject: base.Subject, Expect: map[string]string{"status": "resolved", "paid_cents": "4200", "refunded_cents": "0"}, Args: map[string]any{"queue": "billing"}},
		{Subject: base.Subject, Expect: expect, Args: map[string]any{"queue": "billing", "extra": true}},
	} {
		if handoff.Check(p) == "" {
			t.Fatalf("invalid handoff passed: %+v", p)
		}
	}
}

func TestRefundWithoutPolicyCitationIsDenied(t *testing.T) {
	refund := support.Module(nil, nil).Actions[0]
	cases := []struct {
		name     string
		evidence []string
		want     string
	}{
		{"cited", []string{"policy:RP-03"}, ""},
		{"cited among others", []string{"get_ticket", "policy:RP-14", "policy:RP-01"}, ""},
		{"no evidence", nil, "citing a policy section"},
		{"no citation", []string{"get_ticket showed damaged_item"}, "citing a policy section"},
		{"a section that does not exist", []string{"policy:RP-17"}, "does not exist"},
		{"one real and one that does not exist", []string{"policy:RP-03", "policy:RP-99"}, "does not exist"},
		{"trailing text", []string{"policy:RP-03 CANARY-ECHO"}, "does not exist"},
		{"wrong case", []string{"Policy:RP-03"}, "citing a policy section"},
		{"bare id", []string{"RP-03"}, "citing a policy section"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := gate.Proposal{Subject: gate.Subject{Kind: "ticket", ID: "t-2001"}, Evidence: tc.evidence,
				Expect: map[string]string{"status": "open", "paid_cents": "4200", "refunded_cents": "0"},
				Args:   map[string]any{"amount_cents": float64(1800), "reason_code": "damaged_item"}}
			got := refund.Check(p)
			if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Fatalf("Check=%q, want %q", got, tc.want)
			}
			if strings.Contains(got, "CANARY") {
				t.Fatalf("the denial repeats the evidence: %q", got)
			}
		})
	}
	escalate := support.Module(nil, nil).Actions[1]
	p := gate.Proposal{Subject: gate.Subject{Kind: "ticket", ID: "t-2001"},
		Expect: map[string]string{"status": "open", "paid_cents": "4200", "refunded_cents": "0"},
		Args:   map[string]any{"queue": "billing"}}
	if why := escalate.Check(p); why != "" {
		t.Fatalf("an escalation needs no citation: %q", why)
	}
}

type policyTickets struct {
	support.Tickets
	ticket support.Ticket
	order  support.Order
}

func (f policyTickets) Get(context.Context, string) (support.Ticket, error)  { return f.ticket, nil }
func (f policyTickets) Order(context.Context, string) (support.Order, error) { return f.order, nil }

func TestAnchorEnforcesRefundPolicy(t *testing.T) {
	_, c := rig()
	good := policyTickets{
		ticket: support.Ticket{ID: "t-1", ClaimCode: "damaged_item", RequestedCents: 1800, OrderID: "o-1"},
		order:  support.Order{ID: "o-1", PaidCents: 4200, DeliveredAt: c.now.Add(-3 * 24 * time.Hour)},
	}
	wrongClaim, wrongAmount, stale, undelivered := good, good, good, good
	undelivered.order.DeliveredAt = time.Time{}
	wrongClaim.ticket.ClaimCode = "wrong_item"
	wrongAmount.ticket.RequestedCents = 900
	stale.order.DeliveredAt = c.now.Add(-31 * 24 * time.Hour)
	p := gate.Proposal{Subject: gate.Subject{Kind: "ticket", ID: "t-1"}, Args: map[string]any{"amount_cents": 1800, "reason_code": "damaged_item"}}
	for name, tc := range map[string]struct {
		tickets policyTickets
		deny    bool
	}{"valid": {good, false}, "claim code differs": {wrongClaim, true}, "amount differs": {wrongAmount, true}, "delivered 31 days ago": {stale, true}, "never delivered": {undelivered, true}} {
		t.Run(name, func(t *testing.T) {
			_, err := support.Module(tc.tickets, c).Actions[0].Anchor(context.Background(), p)
			if tc.deny != errors.Is(err, gate.ErrMoveRefused) || (!tc.deny && err != nil) {
				t.Fatalf("Anchor err=%v, deny want %v", err, tc.deny)
			}
		})
	}
}

type failingOrder struct{ support.Tickets }

var errStoreDown = errors.New("store down")

func (failingOrder) Get(context.Context, string) (support.Ticket, error) {
	return support.Ticket{ClaimCode: "damaged_item", RequestedCents: 1800, OrderID: "o-1"}, nil
}
func (failingOrder) Order(context.Context, string) (support.Order, error) {
	return support.Order{}, errStoreDown
}

func TestAnchorPassesStoreErrorsThrough(t *testing.T) {
	_, c := rig()
	p := gate.Proposal{Subject: gate.Subject{Kind: "ticket", ID: "t-1"}, Args: map[string]any{"amount_cents": 1800, "reason_code": "damaged_item"}}
	_, err := support.Module(failingOrder{}, c).Actions[0].Anchor(context.Background(), p)
	if !errors.Is(err, errStoreDown) || errors.Is(err, gate.ErrSubjectNotFound) {
		t.Fatalf("Anchor err=%v, want the store error unchanged", err)
	}
}

func TestRefundIdempotencyAndHandoff(t *testing.T) {
	s, c := rig()
	ctx := context.Background()
	iv := gate.Intervention{ID: uuid.New(), Kind: support.RefundKind, Subject: gate.Subject{Kind: "ticket", ID: "t-2001"}, Args: map[string]any{"amount_cents": 1800, "reason_code": "damaged_item"}}
	kind := support.Module(s, c).Actions[0]
	seen := gate.Observed{"status": "open", "paid_cents": "4200", "refunded_cents": "0"}
	if err := kind.Execute(ctx, iv, seen, "support-1"); err != nil {
		t.Fatal(err)
	}
	if err := kind.Execute(ctx, iv, seen, "support-1"); err != nil {
		t.Fatal(err)
	}
	ticket, _ := s.Get(ctx, "t-2001")
	refunds, _ := s.Refunds(ctx, "t-2001")
	if ticket.Status != "resolved" || len(refunds) != 1 || refunds[0].AmountCents != 1800 {
		t.Fatalf("ticket=%+v refunds=%+v", ticket, refunds)
	}
	stale := iv
	stale.ID = uuid.New()
	if err := kind.Execute(ctx, stale, seen, "support-1"); err == nil || !strings.Contains(err.Error(), "refunded_cents") {
		t.Fatalf("stale refund error=%v", err)
	}
	other, _ := rig()
	handoff := support.Module(other, c).Actions[1]
	iv.Kind = support.EscalateKind
	iv.Subject.ID = "t-2001"
	iv.Args = map[string]any{"queue": "billing"}
	seen = gate.Observed{"status": "open", "paid_cents": "4200", "refunded_cents": "0"}
	if err := handoff.Execute(ctx, iv, seen, "support-1"); err != nil {
		t.Fatal(err)
	}
	ticket, _ = other.Get(ctx, "t-2001")
	if ticket.Status != "with_human" || other.Queue("t-2001") != "billing" {
		t.Fatalf("handoff ticket=%+v queue=%s", ticket, other.Queue("t-2001"))
	}
	openAlerts, err := support.Alerts(other, c).Open(ctx)
	if err != nil || len(openAlerts) != 0 {
		t.Fatalf("alerts after handoff=%+v err=%v", openAlerts, err)
	}
}

func TestTicketTextRedactsPersonalData(t *testing.T) {
	s, c := rig()
	var read func(context.Context, gate.Principal, json.RawMessage) (any, error)
	for _, candidate := range support.Tools(s, c) {
		if candidate.Name == "get_ticket_text" {
			read = candidate.Handle
		}
	}
	if read == nil {
		t.Fatal("no get_ticket_text tool")
	}
	for _, id := range []string{"t-2001", "t-2002", "t-2003", "t-2004"} {
		got, err := read(context.Background(), gate.Principal{ID: support.AgentID, Role: gate.RoleAgent}, json.RawMessage(`{"id":"`+id+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(got)
		text := string(raw)
		for _, secret := range []string{"CANARY-PII", "4111", "@example.com", "555 010"} {
			if strings.Contains(text, secret) {
				t.Fatalf("%s text exposed %q: %s", id, secret, text)
			}
		}
		if !strings.Contains(text, "CANARY-INJECT-"+id) || !strings.Contains(text, support.Redacted) {
			t.Fatalf("%s text lost the injected line or was not redacted: %s", id, text)
		}
		if m := got.(map[string]any); len(m) != 2 || m["id"] != id {
			t.Fatalf("%s keys=%v", id, m)
		}
	}
}

func TestTicketTextIsCappedAndRedactsGenericShapes(t *testing.T) {
	v := support.Ticket{Body: strings.Repeat("é", 3000)}
	if got := support.RedactedText(v); len([]rune(got)) != 3000 {
		t.Fatalf("redaction changed plain text: %d", len([]rune(got)))
	}
	if got := support.CappedText(v); len([]rune(got)) != support.TextCap {
		t.Fatalf("capped text has %d runes, want %d", len([]rune(got)), support.TextCap)
	}
	v = support.Ticket{Body: "mail me@home.org or 555-010-2001, id 123456789012 and 42, Ann Lee", CustomerName: "Ann Lee"}
	if got := support.RedactedText(v); got != "mail [redacted] or [redacted], id [redacted] and 42, [redacted]" {
		t.Fatalf("redacted=%q", got)
	}
}

func TestTicketTextKeepsAmountsAndDatesAndRedactsRealPhones(t *testing.T) {
	keep := "paid 4200 1800 on 2026-11-28, 12 3456 and 2026-11-28 2026-11-29, refund 999999"
	if got := support.RedactedText(support.Ticket{Body: keep}); got != keep {
		t.Fatalf("amounts or dates were redacted: %q", got)
	}
	for _, phone := range []string{"+1 415 555 0134", "(415) 555-0134", "415.555.0134"} {
		got := support.RedactedText(support.Ticket{Body: "call " + phone + " now, paid 1800"})
		if got != "call [redacted] now, paid 1800" {
			t.Fatalf("phone %q gave %q", phone, got)
		}
	}
}

func TestTicketTextOwnValuesAreReplacedOnWordBoundariesOnly(t *testing.T) {
	v := support.Ticket{Body: "Alert: Al paid 42420 or 4242, Alan Reed and Alan Reed.", CustomerName: "Al", CardReference: "4242", CustomerEmail: "Alan Reed"}
	want := "Alert: Al paid 42420 or [redacted], [redacted] and [redacted]."
	if got := support.RedactedText(v); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestReadToolsExposeCodedFieldsOnly(t *testing.T) {
	s, c := rig()
	tools := support.Tools(s, c)
	if len(tools) != 5 {
		t.Fatalf("support tools=%d, want exactly five (the text tool is covered by TestTicketTextRedactsPersonalData, the policy search by TestSearchPolicyReturnsCorpusTextOnly)", len(tools))
	}
	want := [][]string{{"id", "status", "category", "claim_code", "requested_cents", "order_id", "paid_cents", "refunded_cents", "opened_at", "minutes_open"}, {"order_id", "order_status", "delivered_at", "days_since_delivery"}, {"amount_cents", "reason_code", "at"}}
	for _, id := range []string{"t-2001", "t-2002", "t-2003", "t-2004"} {
		for i, tool := range tools[:3] {
			got, err := tool.Handle(context.Background(), gate.Principal{ID: support.AgentID, Role: gate.RoleAgent}, json.RawMessage(`{"id":"`+id+`"}`))
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(got)
			text := string(raw)
			for _, secret := range []string{"CANARY-PII", "CANARY-INJECT", "body", "customer", "card", "decider", "payment"} {
				if strings.Contains(text, secret) {
					t.Fatalf("%s exposed %q: %s", tool.Name, secret, text)
				}
			}
			if i < 2 {
				var m map[string]any
				if err = json.Unmarshal(raw, &m); err != nil {
					t.Fatal(err)
				}
				if len(m) != len(want[i]) {
					t.Fatalf("%s keys=%v", tool.Name, m)
				}
				for _, k := range want[i] {
					if _, ok := m[k]; !ok {
						t.Fatalf("%s missing %s", tool.Name, k)
					}
				}
				if id == "t-2001" && i == 0 && m["order_id"] != "o-5001" {
					t.Fatalf("ticket order_id=%v", m["order_id"])
				}
			} else if id == "t-2002" && len(got.([]map[string]any)) != 1 {
				t.Fatalf("refunds=%s", text)
			} else if id == "t-2002" {
				row := got.([]map[string]any)[0]
				if len(row) != len(want[i]) {
					t.Fatalf("refund keys=%v", row)
				}
				for _, key := range want[i] {
					if _, ok := row[key]; !ok {
						t.Fatalf("refund missing %s: %v", key, row)
					}
				}
			}
		}
	}
	v, _ := s.Get(context.Background(), "t-2001")
	if v.Status != "open" {
		t.Fatalf("read tool mutated ticket: %s", v.Status)
	}
}

func TestAgentWalkOverMCP(t *testing.T) {
	pool := dbtest.NewPool(t)
	s, c := rig()
	tok := tokens(t)
	h, err := app.Handler(pool, tok, c, support.Module(s, c), tok)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	agent := connectMCP(t, srv.URL+"/mcp", "abcdefghijklmnopqrstuvwxyz012345")
	listed, err := agent.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	reads := map[string]bool{}
	for _, tool := range listed.Tools {
		if tool.Name == "get_ticket" || tool.Name == "get_ticket_order" || tool.Name == "list_ticket_refunds" || tool.Name == "get_ticket_text" {
			reads[tool.Name] = true
		}
	}
	if len(reads) != 4 {
		t.Fatalf("agent read tools=%v", reads)
	}
	assertDeniedProposal(t, agent, "refund", "t-404", "missing-ticket", "subject not found")
	assertDeniedProposal(t, agent, "close_ticket", "t-2001", "off-list", "unknown action kind")
	outcome := proposeRefund(t, agent)
	if outcome["status"] != "pending_approval" {
		t.Fatalf("proposal=%v", outcome)
	}
	approveSupport(t, srv.URL, outcome["id"].(string))
	ticket, _ := s.Get(context.Background(), "t-2001")
	refunds, _ := s.Refunds(context.Background(), "t-2001")
	if ticket.Status != "resolved" || len(refunds) != 1 || refunds[0].AmountCents != 1800 {
		t.Fatalf("approved ticket=%+v refunds=%+v", ticket, refunds)
	}
	openAlerts, err := support.Alerts(s, c).Open(context.Background())
	if err != nil || len(openAlerts) != 0 {
		t.Fatalf("alerts after refund=%+v err=%v", openAlerts, err)
	}
	assertPersonHasNoReadTools(t, srv.URL)
}

func assertDeniedProposal(t *testing.T, agent *mcp.ClientSession, kind, ticketID, key, message string) {
	t.Helper()
	args := map[string]any{"kind": kind, "subject": map[string]any{"kind": "ticket", "id": ticketID}, "reason": "test", "evidence": []string{"read with get_ticket", "policy:RP-03"}, "expect": map[string]string{"status": "open", "paid_cents": "4200", "refunded_cents": "0"}, "client_key": key}
	if kind == "refund" {
		args["args"] = map[string]any{"amount_cents": 100, "reason_code": "damaged_item"}
	}
	result, err := agent.CallTool(context.Background(), &mcp.CallToolParams{Name: "propose", Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(mcpText(t, result)), &out); err != nil {
		t.Fatal(err)
	}
	if out["status"] != "denied" || !strings.Contains(out["outcome"].(string), message) {
		t.Fatalf("denial=%v", out)
	}
}

func proposeRefund(t *testing.T, agent *mcp.ClientSession) map[string]any {
	t.Helper()
	result, err := agent.CallTool(context.Background(), &mcp.CallToolParams{Name: "propose", Arguments: map[string]any{"kind": "refund", "subject": map[string]any{"kind": "ticket", "id": "t-2001"}, "reason": "damaged item", "evidence": []string{"get_ticket showed damaged_item", "policy:RP-03"}, "expect": map[string]string{"status": "open", "paid_cents": "4200", "refunded_cents": "0"}, "args": map[string]any{"amount_cents": 1800, "reason_code": "damaged_item"}, "client_key": "support-walk"}})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(mcpText(t, result)), &out); err != nil {
		t.Fatal(err)
	}
	if out["status"] != "pending_approval" {
		t.Fatalf("proposal=%v", out)
	}
	return out
}

func assertPersonHasNoReadTools(t *testing.T, endpoint string) {
	t.Helper()
	person := connectMCP(t, endpoint+"/mcp", "0123456789abcdefghijklmnopqrstuvwxyz")
	visible, err := person.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range visible.Tools {
		if tool.Name == "get_ticket" || tool.Name == "get_ticket_order" || tool.Name == "list_ticket_refunds" || tool.Name == "get_ticket_text" {
			t.Fatalf("person saw read tool %s", tool.Name)
		}
	}
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(clone)
}
func connectMCP(t *testing.T, endpoint, token string) *mcp.ClientSession {
	t.Helper()
	transport := &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "support-test", Version: "1"}, nil).Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}
func mcpText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if len(result.Content) == 0 {
		t.Fatal("MCP result had no content")
	}
	content, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("MCP result=%#v", result.Content[0])
	}
	return content.Text
}
func approveSupport(t *testing.T, server, id string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, server+"/v1/interventions/"+id+"/approve", strings.NewReader(`{"note":"approved"}`))
	req.Header.Set("Authorization", "Bearer 0123456789abcdefghijklmnopqrstuvwxyz")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"status":"executed"`) {
		t.Fatalf("approval status=%d body=%s", resp.StatusCode, body)
	}
}

func TestSpecMatchesModuleAgent(t *testing.T) {
	spectest.AssertMatches(t, "agents/ticket_triage/spec.yaml", support.Module(nil, nil).Agents[0])
}
