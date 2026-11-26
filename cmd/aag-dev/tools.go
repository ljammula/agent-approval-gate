package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

const getWidgetTool = "get_widget"

// getWidget is the demo's one read tool: a widget's id and state. It reads, never writes.
func getWidget(w *widgets) mcpapi.Tool {
	return mcpapi.Tool{
		Name:        getWidgetTool,
		Description: "Read a widget's current state (on or off).",
		InputSchema: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"id": map[string]any{"type": "string", "description": "the widget's id"}},
			"required":             []string{"id"},
			"additionalProperties": false,
		},
		Handle: func(_ context.Context, _ gate.Principal, args json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(args, &in); err != nil {
				return nil, fmt.Errorf("%w: %v", gate.ErrInvalid, err)
			}
			state, err := resetAction{w: w}.read(in.ID)
			if err != nil {
				return nil, err
			}
			return map[string]string{"id": in.ID, stateKey: state}, nil
		},
	}
}
