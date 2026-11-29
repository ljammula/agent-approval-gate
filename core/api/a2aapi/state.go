package a2aapi

import (
	"encoding/json"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// taskFor derives the task from the filing and the newest intervention about its subject since
// it was filed (nil: none yet). Only coded fields leave: the status, the action kind and the
// time. The reason, evidence, notes and decider never do.
//
//	ledger since Filed.At   state       coded content
//	none                    WORKING     none (SUBMITTED in the reply to SendMessage)
//	pending_approval        WORKING     status data {"waiting_on":"approval"}
//	executed                COMPLETED   artifact data {"action":<kind>,"result":"executed"}
//	rejected                REJECTED    none
//	refused, failed,
//	expired, denied         FAILED      status data {"result":<status>}
func taskFor(f Filed, latest *gate.Intervention) Task {
	t := Task{ID: f.TaskID.String(), ContextID: f.TaskID.String(),
		Status: TaskStatus{State: StateWorking, Timestamp: stamp(f.At)}}
	if latest == nil {
		return t
	}
	t.Status.Timestamp = stamp(changed(*latest))
	switch latest.Status {
	case gate.StatusPending:
		t.Status.Message = statusMessage(f, map[string]string{"waiting_on": "approval"})
	case gate.StatusExecuted:
		t.Status.State = StateCompleted
		t.Artifacts = []Artifact{{ArtifactID: "result", Parts: []Part{dataPart(map[string]string{
			"action": string(latest.Kind), "result": string(gate.StatusExecuted)})}}}
	case gate.StatusRejected:
		t.Status.State = StateRejected
	case gate.StatusRefused, gate.StatusFailed, gate.StatusExpired, gate.StatusDenied:
		t.Status.State = StateFailed
		t.Status.Message = statusMessage(f, map[string]string{"result": string(latest.Status)})
	}
	return t
}

// submitted is the task as SendMessage returns it.
func submitted(f Filed) Task {
	t := taskFor(f, nil)
	t.Status.State = StateSubmitted
	return t
}

// changed is when the intervention last moved: its execution or decision, else its creation.
func changed(iv gate.Intervention) time.Time {
	switch {
	case iv.ExecutedAt != nil:
		return *iv.ExecutedAt
	case iv.DecidedAt != nil:
		return *iv.DecidedAt
	}
	return iv.CreatedAt
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func dataPart(v any) Part {
	b, _ := json.Marshal(v)
	return Part{Data: b}
}

func statusMessage(f Filed, data any) *Message {
	return &Message{MessageID: "status-" + f.TaskID.String(), ContextID: f.TaskID.String(), Role: roleAgent, Parts: []Part{dataPart(data)}}
}
