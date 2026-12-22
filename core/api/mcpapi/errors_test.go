package mcpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ljammula/agent-approval-gate/core/api/apitest"
	"github.com/ljammula/agent-approval-gate/core/api/mcpapi"
	"github.com/ljammula/agent-approval-gate/core/api/wire"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/router"
)

const dbDetail = "dial tcp 10.0.0.1:5432: connection refused"

// failsOnce fails its first Finish and Propose with an unexpected error, then passes calls on.
type failsOnce struct {
	mcpapi.Router
	mcpapi.Gate
	failed map[string]bool
}

func (f *failsOnce) fail(name string) error {
	if f.failed[name] {
		return nil
	}
	f.failed[name] = true
	return errors.New(dbDetail)
}

func (f *failsOnce) Finish(ctx context.Context, by gate.Principal, id uuid.UUID, o router.Outcome, note string) error {
	if err := f.fail("finish"); err != nil {
		return err
	}
	return f.Router.Finish(ctx, by, id, o, note)
}

func (f *failsOnce) Propose(ctx context.Context, by gate.Principal, p gate.Proposal) (gate.Intervention, error) {
	if err := f.fail("propose"); err != nil {
		return gate.Intervention{}, err
	}
	return f.Gate.Propose(ctx, by, p)
}

// callResult calls a tool and returns the whole result, as another MCP client would see it.
func callResult(t *testing.T, s *mcp.ClientSession, tool string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	return res
}

func resultText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func isFailure(res *mcp.CallToolResult) bool { return res.Meta["aag/error"] == "failure" }

func TestAFailedToolCallIsMarkedAndTheRetryWorks(t *testing.T) {
	r := apitest.NewRig(t)
	var logs bytes.Buffer
	f := &failsOnce{Router: r.Router, Gate: r.Gate, failed: map[string]bool{}}
	h, err := mcpapi.New(mcpapi.Deps{Gate: f, Router: f, Reports: r.Reports, Ledger: r.Gate},
		mcpapi.Config{Log: slog.New(slog.NewTextHandler(&logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	s := connect(t, serveHandler(t, r, h), apitest.AgentToken)

	task, _ := invoke(t, s, "claim_task", nil)
	taskID := task["task"].(map[string]any)["id"].(string)
	finishArgs := map[string]any{"task_id": taskID, "outcome": "proposed"}

	for name, c := range map[string]struct {
		tool string
		args map[string]any
	}{"finish_task": {"finish_task", finishArgs}, "propose": {"propose", proposeArgs("k1")}} {
		first := callResult(t, s, c.tool, c.args)
		if !first.IsError || !isFailure(first) || resultText(first) != "internal" {
			t.Errorf("%s first call = %+v, want a marked tool error with text internal", name, first)
		}
		if second := callResult(t, s, c.tool, c.args); second.IsError {
			t.Errorf("%s second call = %q, want success", name, resultText(second))
		}
	}
	if got := strings.Count(logs.String(), dbDetail); got != 2 {
		t.Errorf("detail logged %d times, want 2 (one per failed call)", got)
	}
	if ivs, _ := r.Gate.List(context.Background(), gate.Filter{}); len(ivs) != 1 {
		t.Errorf("stored interventions = %d, want exactly 1", len(ivs))
	}
}

func TestARefusalIsNotMarked(t *testing.T) {
	r := apitest.NewRig(t)
	s := connect(t, serve(t, r, mcpapi.Config{}), apitest.AgentToken)
	res := callResult(t, s, "finish_task", map[string]any{"task_id": uuid.NewString(), "outcome": "proposed"})
	if !res.IsError || isFailure(res) || resultText(res) != "task not found" {
		t.Errorf("result = %+v %q, want an unmarked tool error with the table text", res, resultText(res))
	}
}

// causeTool is an extra tool that fails with the cause a fixture case names.
func causeTool(causes map[string]error) mcpapi.Tool {
	return mcpapi.Tool{Name: "cause", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"case": map[string]any{"type": "string"}}},
		Handle: func(_ context.Context, _ gate.Principal, args json.RawMessage) (any, error) {
			var in struct{ Case string }
			_ = json.Unmarshal(args, &in)
			return nil, causes[in.Case]
		}}
}

// TestToolErrorsMatchTheSharedFixture pins the wire form the Python client reads
// (tests/test_adapters.py loads the same file).
func TestToolErrorsMatchTheSharedFixture(t *testing.T) {
	var cases []struct {
		Name   string
		Kind   string
		Result map[string]any
	}
	raw, err := os.ReadFile("testdata/tool_errors.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	causes := map[string]error{
		"refusal":                          wire.BadRequest("no such thing"),
		"refusal whose text says internal": wire.BadRequest("internal error"),
		"failure":                          errors.New(dbDetail),
		"canceled":                         context.Canceled,
	}
	r := apitest.NewRig(t)
	cfg := mcpapi.Config{Extra: []mcpapi.Tool{causeTool(causes)}, Allow: map[string][]string{"a1": {"cause"}}}
	s := connect(t, serve(t, r, cfg), apitest.AgentToken)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			res := callResult(t, s, "cause", map[string]any{"case": c.Name})
			b, _ := json.Marshal(res)
			var got map[string]any
			_ = json.Unmarshal(b, &got)
			dropSDKFields(got)
			if !reflect.DeepEqual(got, c.Result) {
				t.Errorf("wire result = %s, fixture = %v", b, c.Result)
			}
			if want := c.Kind == "failure"; isFailure(res) != want {
				t.Errorf("failure marker = %v, want %v", isFailure(res), want)
			}
		})
	}
}

func TestACanceledCallIsNotLogged(t *testing.T) {
	r := apitest.NewRig(t)
	var logs bytes.Buffer
	cfg := mcpapi.Config{Log: slog.New(slog.NewTextHandler(&logs, nil)),
		Extra: []mcpapi.Tool{causeTool(map[string]error{"c": context.Canceled})}, Allow: map[string][]string{"a1": {"cause"}}}
	s := connect(t, serve(t, r, cfg), apitest.AgentToken)
	if res := callResult(t, s, "cause", map[string]any{"case": "c"}); !isFailure(res) {
		t.Errorf("canceled result = %+v, want a failure", res)
	}
	if logs.Len() != 0 {
		t.Errorf("a canceled call logged %q", logs.String())
	}
}

// dropSDKFields removes what the SDK adds to every result, so that the fixture holds only the
// fields this server decides.
func dropSDKFields(res map[string]any) {
	delete(res, "resultType")
	if meta, ok := res["_meta"].(map[string]any); ok {
		delete(meta, "io.modelcontextprotocol/serverInfo")
		if len(meta) == 0 {
			delete(res, "_meta")
		}
	}
}
