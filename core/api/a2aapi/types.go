package a2aapi

// Protocol facts, pinned 2026-11-29 from the A2A v1.0 specification, "latest":
// https://a2a-protocol.org/latest/specification/ (the repository is github.com/a2aproject/A2A).
//
//   - Binding: JSON-RPC 2.0 over HTTP POST. Methods: SendMessage, SendStreamingMessage, GetTask,
//     ListTasks, CancelTask, SubscribeToTask, GetExtendedAgentCard, and the push notification
//     config methods (Create/Get/List/DeleteTaskPushNotificationConfig). This server serves only
//     SendMessage and GetTask.
//   - SendMessage params: {tenant?, message, configuration?, metadata?}. SendMessageConfiguration:
//     acceptedOutputModes, taskPushNotificationConfig, historyLength, returnImmediately. Its
//     result is {"task": Task} or {"message": Message}, never a bare Task.
//   - GetTask params: {tenant?, id, historyLength?}. Its result is a Task, bare.
//   - Message: messageId, contextId, taskId, role, parts, metadata, extensions, referenceTaskIds.
//   - Part: exactly one of text, raw (base64), url, data (any JSON value), plus metadata, filename,
//     mediaType. There is no "kind" field; the present content field is the type.
//   - Task: id, contextId, status, artifacts, history, metadata. TaskStatus: state, message,
//     timestamp. Artifact: artifactId (required), name, description, parts (required, 1 or
//     more), metadata, extensions.
//   - Enums are ProtoJSON strings: TASK_STATE_{UNSPECIFIED,SUBMITTED,WORKING,COMPLETED,FAILED,
//     CANCELED,INPUT_REQUIRED,REJECTED,AUTH_REQUIRED}; ROLE_USER, ROLE_AGENT.
//   - Agent card: GET /.well-known/agent-card.json. Required: name, description,
//     supportedInterfaces, version, capabilities, defaultInputModes, defaultOutputModes, skills.
//     AgentInterface: url, protocolBinding (JSONRPC), protocolVersion, tenant?. AgentCapabilities:
//     streaming, pushNotifications, extensions, extendedAgentCard (all optional). AgentSkill:
//     id, name, description, tags (required), examples, inputModes, outputModes.
//   - Header A2A-Version: "1.0" (an empty value means 0.3).
//   - Error codes: TaskNotFound -32001, TaskNotCancelable -32002, PushNotificationNotSupported
//     -32003, UnsupportedOperation -32004, ContentTypeNotSupported -32005, InvalidAgentResponse
//     -32006, ExtendedAgentCardNotConfigured -32007, ExtensionSupportRequired -32008,
//     VersionNotSupported -32009; plus JSON-RPC -32700, -32600, -32601, -32602, -32603.

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// Version is the A2A protocol version this server speaks and the A2A-Version value it accepts.
const Version = "1.0"

// JSON-RPC and A2A error codes.
const (
	codeParse           = -32700
	codeInvalidRequest  = -32600
	codeMethodNotFound  = -32601
	codeInvalidParams   = -32602
	codeInternal        = -32603
	codeBusy            = -32000 // JSON-RPC server error range; A2A has no code for a full queue
	codeTaskNotFound    = -32001
	codePushUnsupported = -32003
	codeUnsupportedOp   = -32004
	codeContentType     = -32005
	codeVersion         = -32009
)

// TaskState is a ProtoJSON enum string.
type TaskState string

// The task states this server uses.
const (
	StateSubmitted TaskState = "TASK_STATE_SUBMITTED"
	StateWorking   TaskState = "TASK_STATE_WORKING"
	StateCompleted TaskState = "TASK_STATE_COMPLETED"
	StateFailed    TaskState = "TASK_STATE_FAILED"
	StateRejected  TaskState = "TASK_STATE_REJECTED"
)

const (
	roleUser  = "ROLE_USER"
	roleAgent = "ROLE_AGENT"
)

// Part is one piece of content. Exactly one of Text, Data, URL and Raw is set; a request with
// more than one, or none, is invalid. The pointers tell "absent" from "empty".
type Part struct {
	Text *string         `json:"text,omitempty"`
	Data json.RawMessage `json:"data,omitempty"`
	URL  *string         `json:"url,omitempty"`
	Raw  *string         `json:"raw,omitempty"`
}

// Message is what the client sends and the status carries.
type Message struct {
	MessageID    string   `json:"messageId"`
	ContextID    string   `json:"contextId,omitempty"`
	TaskID       string   `json:"taskId,omitempty"`
	Role         string   `json:"role"`
	Parts        []Part   `json:"parts"`
	Extensions   []string `json:"extensions,omitempty"`
	ReferenceIDs []string `json:"referenceTaskIds,omitempty"`
}

// TaskStatus is where a task stands. Message holds coded content only.
type TaskStatus struct {
	State     TaskState `json:"state"`
	Message   *Message  `json:"message,omitempty"`
	Timestamp string    `json:"timestamp"`
}

// Artifact is a result: one data part of coded fields.
type Artifact struct {
	ArtifactID string `json:"artifactId"`
	Parts      []Part `json:"parts"`
}

// Task is the A2A task: the client's view of a filed request.
type Task struct {
	ID        string     `json:"id"`
	ContextID string     `json:"contextId"`
	Status    TaskStatus `json:"status"`
	Artifacts []Artifact `json:"artifacts,omitempty"`
}

// Skill is one thing the agent offers, as its card lists it.
type Skill struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	Examples    []string `json:"examples,omitempty"`
}

// Card is what the module says about itself. The server adds the protocol fields: the JSON-RPC
// interface, the version, no streaming and no push.
type Card struct {
	Name        string
	Description string
	Version     string // the module's own version, not the protocol's
	URL         string // the absolute URL of POST /a2a
	Skills      []Skill
}

// Validate reports what is missing from the card.
func (c Card) Validate() error {
	var missing []string
	for _, f := range []struct{ name, v string }{{"name", c.Name}, {"description", c.Description}, {"version", c.Version}, {"url", c.URL}} {
		if strings.TrimSpace(f.v) == "" {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("a2a card: missing %s", strings.Join(missing, ", "))
	}
	if u, err := url.Parse(c.URL); err != nil || !u.IsAbs() || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("a2a card: url must be an absolute http or https URL with a host")
	}
	for i, s := range c.Skills {
		if s.ID == "" || s.Name == "" || s.Description == "" || len(s.Tags) == 0 {
			return fmt.Errorf("a2a card: skill %d needs an id, name, description and tags", i)
		}
	}
	return nil
}

type agentInterface struct {
	URL             string `json:"url"`
	ProtocolBinding string `json:"protocolBinding"`
	ProtocolVersion string `json:"protocolVersion"`
}

type capabilities struct {
	Streaming         bool `json:"streaming"`
	PushNotifications bool `json:"pushNotifications"`
}

type agentCard struct {
	Name                string           `json:"name"`
	Description         string           `json:"description"`
	SupportedInterfaces []agentInterface `json:"supportedInterfaces"`
	Version             string           `json:"version"`
	Capabilities        capabilities     `json:"capabilities"`
	DefaultInputModes   []string         `json:"defaultInputModes"`
	DefaultOutputModes  []string         `json:"defaultOutputModes"`
	Skills              []Skill          `json:"skills"`
}

func (c Card) wire() agentCard {
	skills := c.Skills
	if skills == nil {
		skills = []Skill{}
	}
	return agentCard{
		Name: c.Name, Description: c.Description, Version: c.Version,
		SupportedInterfaces: []agentInterface{{URL: c.URL, ProtocolBinding: "JSONRPC", ProtocolVersion: Version}},
		Capabilities:        capabilities{},
		DefaultInputModes:   []string{"application/json", "text/plain"},
		DefaultOutputModes:  []string{"application/json"},
		Skills:              skills,
	}
}

// rpcRequest is the JSON-RPC envelope. ID stays raw so the reply echoes it exactly.
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func fail(code int, format string, args ...any) *rpcError {
	return &rpcError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// errTaskNotFound is the one answer for an unknown id, a malformed id and another principal's
// task, so a caller cannot tell them apart.
var errTaskNotFound = fail(codeTaskNotFound, "task not found")
