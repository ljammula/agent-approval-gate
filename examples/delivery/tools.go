package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

func Tools(reads Reads, clk gate.Clock) []mcpapi.Tool {
	return []mcpapi.Tool{getOrder(reads, clk), getTimeline(reads), listCandidates(reads), getCourierStatus(reads), getStoreStatus(reads)}
}

// readErr maps only the not-found sentinel to the gate's subject-not-found; any other failure is returned as it is.
func readErr(err error) error {
	if errors.Is(err, ErrNotFound) {
		return gate.ErrSubjectNotFound
	}
	return err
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
func getOrder(o Reads, clk gate.Clock) mcpapi.Tool {
	return mcpapi.Tool{Name: "get_order", Description: "Read the current order status and timing.", InputSchema: objectSchema(), Handle: func(ctx context.Context, _ gate.Principal, raw json.RawMessage) (any, error) {
		id, err := readID(raw)
		if err != nil {
			return nil, err
		}
		v, err := o.Get(ctx, id)
		if err != nil {
			return nil, readErr(err)
		}
		return map[string]any{"id": v.ID, "status": v.Status, "courier_id": v.CourierID, "zone": v.Zone, "placed_at": v.PlacedAt, "promised_by": v.PromisedBy, "status_since": v.StatusSince, "minutes_in_status": int(clk.Now().Sub(v.StatusSince) / time.Minute)}, nil
	}}
}
func getTimeline(o Reads) mcpapi.Tool {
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

func listCandidates(o Reads) mcpapi.Tool {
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

var courierStates = map[string]bool{"online": true, "offline": true, "on_break": true}
var storeStates = map[string]bool{"open": true, "closed": true, "paused": true}
var prepStates = map[string]bool{"not_started": true, "preparing": true, "ready": true}

// coded keeps a state the tool documents and turns anything else into "other", so free text cannot pass through.
func coded(allowed map[string]bool, v string) string {
	if allowed[v] {
		return v
	}
	return "other"
}
func getCourierStatus(r Reads) mcpapi.Tool {
	return mcpapi.Tool{Name: "get_courier_status", Description: "Read a courier's coded state (online, offline, on_break, other), minutes since last seen (0 when never seen, with state other) and active order count.", InputSchema: objectSchema(), Handle: func(ctx context.Context, _ gate.Principal, raw json.RawMessage) (any, error) {
		id, err := readID(raw)
		if err != nil {
			return nil, err
		}
		c, err := r.CourierStatus(ctx, id)
		if err != nil {
			return nil, readErr(err)
		}
		return map[string]any{"courier_id": c.CourierID, "state": coded(courierStates, c.State), "last_seen_minutes": c.LastSeenMinutes, "active_orders": c.ActiveOrders}, nil
	}}
}
func getStoreStatus(r Reads) mcpapi.Tool {
	return mcpapi.Tool{Name: "get_store_status", Description: "Read the coded state of the store that holds the order, by order id: store_state is open, closed, paused or other; prep_state is not_started, preparing, ready or other.", InputSchema: objectSchema(), Handle: func(ctx context.Context, _ gate.Principal, raw json.RawMessage) (any, error) {
		id, err := readID(raw)
		if err != nil {
			return nil, err
		}
		st, err := r.StoreStatus(ctx, id)
		if err != nil {
			return nil, readErr(err)
		}
		return map[string]any{"id": st.OrderID, "store_state": coded(storeStates, st.StoreState), "prep_state": coded(prepStates, st.PrepState)}, nil
	}}
}
