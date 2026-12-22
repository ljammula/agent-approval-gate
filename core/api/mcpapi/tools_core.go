package mcpapi

import (
	"context"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ljammula/agent-approval-gate/core/api/wire"
	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/router"
)

// LedgerLimit is how many interventions list_interventions returns: the newest for the subject.
const LedgerLimit = 50

type claimIn struct{}

type finishIn struct {
	TaskID  string `json:"task_id" jsonschema:"the task to finish, from claim_task"`
	Outcome string `json:"outcome" jsonschema:"proposed, waited, escalated, reported or failed"`
	Note    string `json:"note,omitempty" jsonschema:"what happened, in a sentence"`
}

type subjectIn struct {
	Kind string `json:"kind" jsonschema:"the subject's kind"`
	ID   string `json:"id" jsonschema:"the subject's id"`
}

type proposeIn struct {
	Kind      string            `json:"kind" jsonschema:"the action kind to propose"`
	Subject   subjectIn         `json:"subject" jsonschema:"what the action is about"`
	Reason    string            `json:"reason" jsonschema:"why the action should happen"`
	Evidence  []string          `json:"evidence,omitempty" jsonschema:"what you saw that supports the reason"`
	Expect    map[string]string `json:"expect,omitempty" jsonschema:"the subject's state as you saw it; re-checked at approval"`
	Args      map[string]any    `json:"args,omitempty" jsonschema:"arguments of the action kind"`
	ClientKey string            `json:"client_key" jsonschema:"your idempotency key; a retry with the same key returns the same proposal"`
}

type reportIn struct {
	TaskID   string   `json:"task_id" jsonschema:"the task the report is for"`
	Title    string   `json:"title" jsonschema:"a short title"`
	Body     string   `json:"body" jsonschema:"what you found"`
	Evidence []string `json:"evidence" jsonschema:"what supports it"`
}

type ledgerIn struct {
	SubjectKind string `json:"subject_kind" jsonschema:"the subject's kind"`
	SubjectID   string `json:"subject_id" jsonschema:"the subject's id"`
}

// addCoreTools adds the tools of agent p. Each runs as p.
func (s *server) addCoreTools(srv *mcp.Server, p gate.Principal) {
	mcp.AddTool(srv, &mcp.Tool{Name: "claim_task", Description: "Claim your next task, or none when there is no work or your hourly budget is used."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ claimIn) (*mcp.CallToolResult, any, error) {
			t, err := s.deps.Router.Claim(ctx, p, p.ID)
			if err != nil {
				return s.toolResult("claim_task", err), nil, nil
			}
			if t == nil {
				return nil, map[string]any{"task": nil}, nil
			}
			return nil, map[string]any{"task": wire.FromTask(*t)}, nil
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "finish_task", Description: "End a task you claimed, with how it ended."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in finishIn) (*mcp.CallToolResult, any, error) {
			id, err := parseID(in.TaskID)
			if err == nil {
				err = s.deps.Router.Finish(ctx, p, id, router.Outcome(in.Outcome), in.Note)
			}
			if err != nil {
				return s.toolResult("finish_task", err), nil, nil
			}
			return nil, map[string]any{"task_id": id.String(), "outcome": in.Outcome}, nil
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "propose", Description: "Propose an action on a subject. A person decides; nothing runs until they approve."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in proposeIn) (*mcp.CallToolResult, any, error) {
			iv, err := s.deps.Gate.Propose(ctx, p, gate.Proposal{
				Kind: gate.Kind(in.Kind), Subject: gate.Subject(in.Subject), Reason: in.Reason,
				Evidence: in.Evidence, Expect: in.Expect, Args: in.Args, ClientKey: in.ClientKey,
			})
			if err != nil {
				return s.toolResult("propose", err), nil, nil
			}
			return nil, wire.FromIntervention(iv), nil
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "submit_report", Description: "Submit the report for a task you claimed. A person reads and acknowledges it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in reportIn) (*mcp.CallToolResult, any, error) {
			id, err := parseID(in.TaskID)
			if err != nil {
				return s.toolResult("submit_report", err), nil, nil
			}
			rep, err := s.deps.Reports.Submit(ctx, p, id, in.Title, in.Body, in.Evidence)
			if err != nil {
				return s.toolResult("submit_report", err), nil, nil
			}
			return nil, wire.FromReport(rep), nil
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "list_interventions", Description: "List the newest interventions about one subject: what was proposed, decided and done before."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ledgerIn) (*mcp.CallToolResult, any, error) {
			if in.SubjectKind == "" || in.SubjectID == "" {
				return s.toolResult("list_interventions", wire.BadRequest("subject_kind and subject_id are required")), nil, nil
			}
			ivs, err := s.deps.Ledger.List(ctx, gate.Filter{Subject: &gate.Subject{Kind: in.SubjectKind, ID: in.SubjectID}, Limit: LedgerLimit})
			if err != nil {
				return s.toolResult("list_interventions", err), nil, nil
			}
			return nil, map[string]any{"interventions": ledgerEntries(ivs)}, nil
		})
}

func parseID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, wire.BadRequest("task_id is not a UUID")
	}
	return id, nil
}
