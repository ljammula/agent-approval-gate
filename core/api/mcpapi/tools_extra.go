package mcpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// Tool is an extra tool an example adds to the server. Handle gets the caller's principal, never
// one named in the arguments, and the raw arguments after the schema check; its result is sent
// as JSON, and its error as a tool error.
type Tool struct {
	Name        string
	Description string
	// InputSchema is a JSON Schema of type object, as a value that marshals to one.
	InputSchema any
	Handle      func(ctx context.Context, by gate.Principal, args json.RawMessage) (any, error)
}

func (s *server) registerExtras(tools []Tool) error {
	for _, t := range tools {
		switch {
		case t.Name == "" || t.Handle == nil || t.InputSchema == nil:
			return fmt.Errorf("extra tool %q needs a name, a schema and a handler", t.Name)
		case slices.Contains(coreToolNames, t.Name):
			return fmt.Errorf("extra tool %q has the name of a core tool", t.Name)
		}
		if _, dup := s.extra[t.Name]; dup {
			return fmt.Errorf("extra tool %q is defined twice", t.Name)
		}
		s.extra[t.Name] = t
	}
	return nil
}

func (s *server) addExtraTool(srv *mcp.Server, p gate.Principal, t Tool) {
	srv.AddTool(&mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			out, err := t.Handle(ctx, p, req.Params.Arguments)
			if err != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: s.toolError(t.Name, err).Error()}}}, nil
			}
			raw, err := json.Marshal(out)
			if err != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: s.toolError(t.Name, err).Error()}}}, nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}, nil
		})
}
