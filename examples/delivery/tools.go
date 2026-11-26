package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

func Tools(orders Orders, clk gate.Clock) []mcpapi.Tool {
	return []mcpapi.Tool{getOrder(orders, clk), getTimeline(orders), listCandidates(orders)}
}
func objectSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}, "required": []string{"id"}, "additionalProperties": false}
}
func readID(raw json.RawMessage) (string, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", fmt.Errorf("%w: %v", gate.ErrInvalid, err)
	}
	return in.ID, nil
}
func getOrder(o Orders, clk gate.Clock) mcpapi.Tool {
	return mcpapi.Tool{Name: "get_order", Description: "Read the current order status and timing.", InputSchema: objectSchema(), Handle: func(ctx context.Context, _ gate.Principal, raw json.RawMessage) (any, error) {
		id, err := readID(raw)
		if err != nil {
			return nil, err
		}
		v, err := o.Get(ctx, id)
		if err != nil {
			return nil, gate.ErrSubjectNotFound
		}
		return map[string]any{"id": v.ID, "status": v.Status, "courier_id": v.CourierID, "zone": v.Zone, "placed_at": v.PlacedAt, "promised_by": v.PromisedBy, "status_since": v.StatusSince, "minutes_in_status": int(clk.Now().Sub(v.StatusSince) / time.Minute)}, nil
	}}
}
func getTimeline(o Orders) mcpapi.Tool {
	return mcpapi.Tool{Name: "get_order_timeline", Description: "Read the order's coded status timeline.", InputSchema: objectSchema(), Handle: func(ctx context.Context, _ gate.Principal, raw json.RawMessage) (any, error) {
		id, err := readID(raw)
		if err != nil {
			return nil, err
		}
		rows, err := o.Timeline(ctx, id)
		if err != nil {
			return nil, err
		}
		for i := range rows {
			if !reasonCodes[rows[i].ReasonCode] {
				rows[i].ReasonCode = "other"
			}
		}
		return rows, nil
	}}
}

var reasonCodes = map[string]bool{"order_placed": true, "prepared": true, "courier_assigned": true, "courier_unassigned": true, "order_cancelled": true, "picked_up": true, "delivered": true, "store_closed": true, "out_of_stock": true, "other": true}

func listCandidates(o Orders) mcpapi.Tool {
	return mcpapi.Tool{Name: "list_courier_candidates", Description: "List nearby eligible couriers by distance.", InputSchema: objectSchema(), Handle: func(ctx context.Context, _ gate.Principal, raw json.RawMessage) (any, error) {
		id, err := readID(raw)
		if err != nil {
			return nil, err
		}
		candidates, err := o.Candidates(ctx, id)
		if err != nil {
			return nil, err
		}
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].DistanceKM < candidates[j].DistanceKM })
		if len(candidates) > 5 {
			candidates = candidates[:5]
		}
		return candidates, nil
	}}
}
