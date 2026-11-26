package mcpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// Tool is an extra tool an example adds to the server. Handle gets the caller's principal, never
// one named in the arguments, and the raw arguments, which are always a JSON object that matches
// InputSchema: a call whose arguments are not an object or do not match is refused as a tool
// error and Handle does not run. Absent or null arguments reach Handle as {}. Its result is sent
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
		resolved, err := resolveSchema(t.InputSchema)
		if err != nil {
			return fmt.Errorf("extra tool %q: input schema: %w", t.Name, err)
		}
		s.extra[t.Name] = t
		s.schemas[t.Name] = resolved
	}
	return nil
}

// resolveSchema turns a schema value into a schema that can validate, once, when the server is built.
func resolveSchema(v any) (*jsonschema.Resolved, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var sch jsonschema.Schema
	if err := json.Unmarshal(raw, &sch); err != nil {
		return nil, err
	}
	return sch.Resolve(nil)
}

// checkArguments returns the arguments as Handle gets them, or the reason they are refused.
func checkArguments(sch *jsonschema.Resolved, raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage(`{}`)
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("arguments are not valid JSON: %w", err)
	}
	if _, ok := v.(map[string]any); !ok {
		return nil, errors.New("arguments must be a JSON object")
	}
	if err := sch.Validate(v); err != nil {
		return nil, fmt.Errorf("arguments do not match the input schema: %w", err)
	}
	return raw, nil
}

func refusal(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func (s *server) addExtraTool(srv *mcp.Server, p gate.Principal, t Tool) {
	srv.AddTool(&mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args, err := checkArguments(s.schemas[t.Name], req.Params.Arguments)
			if err != nil {
				return refusal(err.Error()), nil
			}
			out, err := t.Handle(ctx, p, args)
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
