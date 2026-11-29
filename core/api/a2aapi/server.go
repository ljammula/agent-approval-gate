// Package a2aapi is the inbox an outside agent reaches over the A2A protocol: it files a request
// and polls it, and a person's approval is what finishes it.
package a2aapi

// Pattern: Inter-Agent Communication (A2A). Sources: Gulli, "Agentic Design Patterns"
// (Inter-Agent Communication); the A2A v1.0 specification, pinned in types.go.
//
// Problem: a party outside the organisation has an agent of its own and wants to hand ours a
// request. Giving it a bearer token for the people's API or the agent tools would let it read
// the ledger or propose actions, and letting it write free text into a decision would hand it a
// prompt injection.
//
// Flow:
//
//	1. client   POST /a2a with a bearer token, A2A-Version: 1.0 and a JSON-RPC request
//	2. auth     the middleware sets the principal; only the outside role is admitted here
//	3. check    one request (no batch), under the body cap, a known version, a known method
//	4. file     SendMessage: one data part and at most one short text part go to the Inbox,
//	            which files the request and returns its task id; the reply is state SUBMITTED
//	5. poll     GetTask: the Inbox finds the task, for this principal only
//	6. derive   the state comes from the gate's ledger for the filed subject: working, working
//	            with {"waiting_on":"approval"}, completed, rejected or failed; coded fields only
//
// Switch: Module.Inbox in core/app. A nil Inbox mounts neither the agent card nor /a2a, and the
// outside role reaches nothing: the app refuses it on /v1 and /mcp.
//
// Scenario: the walk. An outside client sends a request with a claim code and an amount and
// polls it: working. An agent proposes an action over MCP: working, waiting on approval. A
// person approves over HTTP: completed, with the action's name. A second request is rejected
// by the person: rejected. The outside token's attempt to propose is refused.
//
// Cost: one ledger read for each poll, and a filing for each request, so the Inbox must cap
// open filings for each principal. No state of its own: no migration, no task table.
//
// Not for: streaming, push notifications, cancel, follow-up messages in one task, or anything
// the outside party should decide: it chooses the coded fields within bounds, and a person
// decides.
//
// Eval: TestSendMessageFilesAndReturnsSubmitted, TestSendMessageRefusesWhatIsNotOneDataPartAndShortText,
// TestGetTaskDerivesTheStateFromTheLedger, TestGetTaskFollowsTheGateFromPendingToCompleted,
// TestAnotherPrincipalsTaskLooksUnknown, TestOnlyTheOutsideRoleIsAdmitted,
// TestBatchAndOversizedBodiesAreRefused, TestVersionHeaderIsRequired,
// TestSendMessageReplayAnswersTheCurrentState, TestFakeInboxMeetsTheInboxContract.
// TestA2AWalk is added with the first inbox, phase 18b.
//
// Walk: go test ./examples/... -run TestA2AWalk -v (added with the first inbox, phase 18b)

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

// Limits on what an outside party may send.
const (
	MaxBodyBytes = 64 << 10
	MaxTextRunes = 4000
	maxIDLen     = 200
)

// Request is a filed message: the coded data and the optional free text.
type Request struct {
	MessageID string
	Text      string
	Data      map[string]any
}

// Filed is what the Inbox keeps about a request: enough to find its ledger rows again.
type Filed struct {
	TaskID  uuid.UUID
	Subject gate.Subject
	At      time.Time
	// Replay is set when File recognised the (principal, MessageID) and returned the request it
	// filed before; SendMessage then answers with the task's current state.
	Replay bool
}

var (
	// ErrTaskNotFound: no such task for this principal. Return it for another principal's task
	// and for anything the principal may not file against, so the two look alike.
	ErrTaskNotFound = errors.New("task not found")
	// ErrBusy: the principal has too many open requests.
	ErrBusy = errors.New("too many open requests")
)

// ClientError is an Inbox's refusal of the data it was given. Msg goes back to the client as
// written, so it must say what is wrong with the input and nothing about the system: no ids, no
// hosts, no driver text. Any other error an Inbox returns, wrapped or not, is logged and
// answered with "internal error".
type ClientError struct{ Msg string }

func (e *ClientError) Error() string { return e.Msg }

// Inbox is what the server needs of the module that owns the filed requests.
//
// Contract (a2aapitest.RunInboxContract checks it): every filing gets its own subject and its own
// task id. GetTask reads the ledger by subject, so two filings on one subject would see each
// other's outcomes: a person's approval of one would complete the other. File is idempotent on
// (principal, MessageID): a replay returns the same Filed with Replay set. Find returns
// ErrTaskNotFound for another principal's task and for an unknown id alike.
type Inbox interface {
	// File files a request for by. It is idempotent on (principal, MessageID).
	File(ctx context.Context, by gate.Principal, r Request) (Filed, error)
	// Find returns the request that by filed with that task id, or ErrTaskNotFound.
	Find(ctx context.Context, by gate.Principal, taskID uuid.UUID) (Filed, error)
}

// Ledger is the part of the gate that says what became of a subject.
type Ledger interface {
	List(ctx context.Context, f gate.Filter) ([]gate.Intervention, error)
}

// Deps are what the server is built from.
type Deps struct {
	Inbox  Inbox
	Ledger Ledger
	Card   Card
	Log    *slog.Logger // nil: slog.Default()
}

// Server serves the agent card and the JSON-RPC endpoint.
type Server struct {
	Deps
	card []byte
}

// New checks the card and returns the server.
func New(d Deps) (*Server, error) {
	if d.Inbox == nil || d.Ledger == nil {
		return nil, errors.New("a2a: an inbox and a ledger are required")
	}
	if err := d.Card.Validate(); err != nil {
		return nil, err
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	card, err := json.Marshal(d.Card.wire())
	if err != nil {
		return nil, err
	}
	return &Server{Deps: d, card: card}, nil
}

// CardHandler serves the public agent card. Mount it with no authentication.
func (s *Server) CardHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(s.card)
	})
}

// RPCHandler serves POST /a2a. Wrap it in auth.Require: it admits only the outside role.
func (s *Server) RPCHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who, ok := auth.PrincipalFrom(r.Context())
		switch {
		case !ok:
			auth.WriteUnauthorized(w)
		case who.Role != auth.RoleOutside:
			auth.WriteForbidden(w)
		case r.Method != http.MethodPost:
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
		default:
			s.serve(w, r, who)
		}
	})
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request, who gate.Principal) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			reply(w, http.StatusRequestEntityTooLarge, nil, nil, fail(codeInvalidRequest, "request body over %d bytes", MaxBodyBytes))
			return
		}
		reply(w, http.StatusBadRequest, nil, nil, fail(codeParse, "unreadable request"))
		return
	}
	req, rerr := parseEnvelope(body)
	if rerr != nil {
		reply(w, http.StatusOK, req.ID, nil, rerr)
		return
	}
	if r.Header.Get("A2A-Version") != Version {
		reply(w, http.StatusOK, req.ID, nil, fail(codeVersion, "A2A-Version %s is required", Version))
		return
	}
	result, rerr := s.dispatch(r.Context(), who, req)
	reply(w, http.StatusOK, req.ID, result, rerr)
}

func reply(w http.ResponseWriter, status int, id json.RawMessage, result any, e *rpcError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(rpcResponse{JSONRPC: "2.0", ID: id, Result: result, Error: e})
}

// parseEnvelope reads one JSON-RPC request. The returned request carries the id when it could be
// read, so the error reply can echo it.
func parseEnvelope(body []byte) (rpcRequest, *rpcError) {
	var req rpcRequest
	if t := strings.TrimSpace(string(body)); strings.HasPrefix(t, "[") {
		return req, fail(codeInvalidRequest, "a batch is not supported")
	}
	if err := json.Unmarshal(body, &req); err != nil {
		req = rpcRequest{}
		return req, fail(codeParse, "not valid JSON")
	}
	switch {
	case req.JSONRPC != "2.0" || req.Method == "":
		return req, fail(codeInvalidRequest, "not a JSON-RPC 2.0 request")
	case len(req.ID) == 0 || (req.ID[0] != '"' && !(req.ID[0] >= '0' && req.ID[0] <= '9') && req.ID[0] != '-'):
		req.ID = nil
		return req, fail(codeInvalidRequest, "the request needs a string or number id")
	}
	return req, nil
}

func (s *Server) dispatch(ctx context.Context, who gate.Principal, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "SendMessage":
		return s.sendMessage(ctx, who, req.Params)
	case "GetTask":
		return s.getTask(ctx, who, req.Params)
	case "CreateTaskPushNotificationConfig", "GetTaskPushNotificationConfig",
		"ListTaskPushNotificationConfigs", "DeleteTaskPushNotificationConfig":
		return nil, fail(codePushUnsupported, "push notifications are not supported")
	case "SendStreamingMessage", "SubscribeToTask", "CancelTask", "ListTasks", "GetExtendedAgentCard":
		return nil, fail(codeUnsupportedOp, "%s is not supported", req.Method)
	}
	return nil, fail(codeMethodNotFound, "unknown method")
}

func (s *Server) sendMessage(ctx context.Context, who gate.Principal, params json.RawMessage) (any, *rpcError) {
	var p struct {
		Message *Message `json:"message"`
	}
	if rerr := decodeParams("SendMessage", params, &p); rerr != nil {
		return nil, rerr
	}
	if p.Message == nil {
		return nil, fail(codeInvalidParams, "SendMessage params need a message")
	}
	req, rerr := readMessage(*p.Message)
	if rerr != nil {
		return nil, rerr
	}
	f, err := s.Inbox.File(ctx, who, req)
	if err != nil {
		return nil, s.inboxError(err)
	}
	if f.Replay {
		task, rerr := s.current(ctx, f)
		return map[string]any{"task": task}, rerr
	}
	return map[string]any{"task": submitted(f)}, nil
}

// readMessage checks a message and returns what the Inbox files: one data object, at most one
// short text, no files, no follow-up to a task.
func readMessage(m Message) (Request, *rpcError) {
	if m.TaskID != "" || len(m.ReferenceIDs) > 0 {
		return Request{}, fail(codeUnsupportedOp, "follow-up messages are not supported")
	}
	if m.Role != roleUser || m.MessageID == "" || len(m.MessageID) > maxIDLen || !utf8.ValidString(m.MessageID) {
		return Request{}, fail(codeInvalidParams, "the message needs role %s and a messageId of 1 to %d bytes", roleUser, maxIDLen)
	}
	req := Request{MessageID: m.MessageID}
	var data, texts int
	for _, part := range m.Parts {
		if rerr := readPart(part, &req, &data, &texts); rerr != nil {
			return Request{}, rerr
		}
	}
	if data != 1 || texts > 1 {
		return Request{}, fail(codeInvalidParams, "the message needs exactly one data part and at most one text part")
	}
	return req, nil
}

func readPart(part Part, req *Request, data, texts *int) *rpcError {
	if part.URL != nil || part.Raw != nil {
		return fail(codeContentType, "file parts are not accepted")
	}
	switch {
	case part.Text != nil && part.Data == nil:
		*texts++
		if utf8.RuneCountInString(*part.Text) > MaxTextRunes {
			return fail(codeInvalidParams, "the text is over %d characters", MaxTextRunes)
		}
		req.Text = *part.Text
	case part.Data != nil && part.Text == nil:
		*data++
		var obj map[string]any
		if err := json.Unmarshal(part.Data, &obj); err != nil || obj == nil {
			return fail(codeInvalidParams, "the data part must be a JSON object")
		}
		req.Data = obj
	default:
		return fail(codeInvalidParams, "a part holds exactly one of text and data")
	}
	return nil
}

func (s *Server) getTask(ctx context.Context, who gate.Principal, params json.RawMessage) (any, *rpcError) {
	var p struct {
		ID string `json:"id"`
	}
	if rerr := decodeParams("GetTask", params, &p); rerr != nil {
		return nil, rerr
	}
	if p.ID == "" {
		return nil, fail(codeInvalidParams, "GetTask params need a task id")
	}
	id, err := uuid.Parse(p.ID)
	if err != nil {
		return nil, errTaskNotFound
	}
	f, err := s.Inbox.Find(ctx, who, id)
	if err != nil {
		return nil, s.inboxError(err)
	}
	task, rerr := s.current(ctx, f)
	if rerr != nil {
		return nil, rerr
	}
	return task, nil
}

// current is the task as the ledger stands now: the newest row on its subject since it was
// filed. That is why each filing needs a subject of its own (see Inbox).
func (s *Server) current(ctx context.Context, f Filed) (Task, *rpcError) {
	ivs, err := s.Ledger.List(ctx, gate.Filter{Subject: &f.Subject, Since: f.At, Limit: 1})
	if err != nil {
		s.Log.Error("a2a: ledger read failed", "err", err)
		return Task{}, fail(codeInternal, "internal error")
	}
	var latest *gate.Intervention
	if len(ivs) > 0 {
		latest = &ivs[0]
	}
	return taskFor(f, latest), nil
}

// decodeParams reads a method's params into v. The error names the method and, for a field of
// the wrong type, the field; it never echoes a value the client sent.
func decodeParams(method string, raw json.RawMessage, v any) *rpcError {
	if len(raw) == 0 {
		return fail(codeInvalidParams, "%s params are missing", method)
	}
	err := json.Unmarshal(raw, v)
	var typeErr *json.UnmarshalTypeError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &typeErr) && typeErr.Field != "":
		return fail(codeInvalidParams, "%s params are not valid: field %q has the wrong type", method, typeErr.Field)
	case errors.As(err, &typeErr):
		return fail(codeInvalidParams, "%s params are not valid: expected a JSON object", method)
	}
	return fail(codeInvalidParams, "%s params are not valid JSON", method)
}

// inboxError turns an Inbox error into the reply. Anything it does not know is logged and
// answered with nothing but "internal error".
func (s *Server) inboxError(err error) *rpcError {
	var clientErr *ClientError
	switch {
	case errors.Is(err, ErrTaskNotFound):
		return errTaskNotFound
	case errors.As(err, &clientErr):
		return fail(codeInvalidParams, "%s", clientErr.Msg)
	case errors.Is(err, ErrBusy):
		return fail(codeBusy, "%s", ErrBusy.Error())
	}
	s.Log.Error("a2a: inbox failed", "err", err)
	return fail(codeInternal, "internal error")
}
