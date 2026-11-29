package support

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"time"
)

func Tools(t Tickets, clk gate.Clock) []mcpapi.Tool {
	return []mcpapi.Tool{getTicket(t, clk), getTicketOrder(t, clk), listTicketRefunds(t), getTicketText(t), searchRefundPolicy()}
}
func ticketSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}, "required": []string{"id"}, "additionalProperties": false}
}
func ticketID(raw json.RawMessage) (string, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", fmt.Errorf("%w: %v", gate.ErrInvalid, err)
	}
	return in.ID, nil
}
func getTicket(t Tickets, clk gate.Clock) mcpapi.Tool {
	return mcpapi.Tool{Name: "get_ticket", Description: "Read coded ticket and order facts.", InputSchema: ticketSchema(), Handle: func(ctx context.Context, _ gate.Principal, raw json.RawMessage) (any, error) {
		id, err := ticketID(raw)
		if err != nil {
			return nil, err
		}
		v, err := t.Get(ctx, id)
		if err != nil {
			return nil, gate.ErrSubjectNotFound
		}
		o, err := t.Order(ctx, v.OrderID)
		if err != nil {
			return nil, err
		}
		rs, err := t.Refunds(ctx, id)
		if err != nil {
			return nil, err
		}
		total := refundTotal(rs)
		return map[string]any{"id": v.ID, "status": v.Status, "category": category(v.Category), "claim_code": claimCode(v.ClaimCode), "requested_cents": v.RequestedCents, "order_id": o.ID, "paid_cents": o.PaidCents, "refunded_cents": total, "opened_at": v.OpenedAt, "minutes_open": int(clk.Now().Sub(v.OpenedAt) / time.Minute)}, nil
	}}
}
func getTicketOrder(t Tickets, clk gate.Clock) mcpapi.Tool {
	return mcpapi.Tool{Name: "get_ticket_order", Description: "Read coded order delivery facts.", InputSchema: ticketSchema(), Handle: func(ctx context.Context, _ gate.Principal, raw json.RawMessage) (any, error) {
		id, err := ticketID(raw)
		if err != nil {
			return nil, err
		}
		v, err := t.Get(ctx, id)
		if err != nil {
			return nil, gate.ErrSubjectNotFound
		}
		o, err := t.Order(ctx, v.OrderID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"order_id": o.ID, "order_status": o.Status, "delivered_at": o.DeliveredAt, "days_since_delivery": int(clk.Now().Sub(o.DeliveredAt) / (24 * time.Hour))}, nil
	}}
}
func listTicketRefunds(t Tickets) mcpapi.Tool {
	return mcpapi.Tool{Name: "list_ticket_refunds", Description: "List prior coded refunds.", InputSchema: ticketSchema(), Handle: func(ctx context.Context, _ gate.Principal, raw json.RawMessage) (any, error) {
		id, err := ticketID(raw)
		if err != nil {
			return nil, err
		}
		rows, err := t.Refunds(ctx, id)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			reason := r.ReasonCode
			if !claimCodes[reason] {
				reason = "other"
			}
			out = append(out, map[string]any{"amount_cents": r.AmountCents, "reason_code": reason, "at": r.At})
		}
		return out, nil
	}}
}
func claimCode(v string) string {
	if claimCodes[v] {
		return v
	}
	return "other"
}
func refundTotal(rs []RefundRecord) int {
	n := 0
	for _, r := range rs {
		n += r.AmountCents
	}
	return n
}
