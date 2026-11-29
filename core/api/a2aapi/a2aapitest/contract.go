// Package a2aapitest is the contract every a2aapi.Inbox must meet. An implementation runs
// RunInboxContract in its own tests.
package a2aapitest

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/api/a2aapi"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

// Requests builds a request the inbox under test accepts, for a principal and a message id. Two
// calls with different message ids must give two requests the inbox files separately.
type Requests func(by gate.Principal, messageID string) a2aapi.Request

// The two outside principals the contract files as.
var (
	First  = gate.Principal{ID: "contract-1", Role: auth.RoleOutside}
	Second = gate.Principal{ID: "contract-2", Role: auth.RoleOutside}
)

// RunInboxContract runs the contract against a new inbox for each case:
//
//   - two filings by one principal, and by two principals, get distinct subjects and task ids;
//   - a replay of the same (principal, message id) returns the same task and is marked Replay;
//   - Find returns what File filed for the same principal, and ErrTaskNotFound for another
//     principal's task and for an unknown id.
func RunInboxContract(t *testing.T, newInbox func(t *testing.T) a2aapi.Inbox, request Requests) {
	t.Helper()
	t.Run("distinct subjects and tasks", func(t *testing.T) { distinct(t, newInbox(t), request) })
	t.Run("replay returns the same task", func(t *testing.T) { replay(t, newInbox(t), request) })
	t.Run("find is scoped to the filer", func(t *testing.T) { scoped(t, newInbox(t), request) })
}

func file(t *testing.T, in a2aapi.Inbox, by gate.Principal, id string, request Requests) a2aapi.Filed {
	t.Helper()
	f, err := in.File(context.Background(), by, request(by, id))
	if err != nil {
		t.Fatalf("File(%s, %s): %v", by.ID, id, err)
	}
	return f
}

func distinct(t *testing.T, in a2aapi.Inbox, request Requests) {
	filings := []a2aapi.Filed{
		file(t, in, First, "m1", request), file(t, in, First, "m2", request), file(t, in, Second, "m1", request),
	}
	for i, a := range filings {
		for _, b := range filings[i+1:] {
			if a.TaskID == b.TaskID {
				t.Errorf("two filings share task id %s", a.TaskID)
			}
			if a.Subject == b.Subject {
				t.Errorf("two filings share subject %+v: their outcomes would mix", a.Subject)
			}
		}
		if a.TaskID == uuid.Nil || a.At.IsZero() || a.Replay {
			t.Errorf("a new filing is incomplete or marked a replay: %+v", a)
		}
	}
}

func replay(t *testing.T, in a2aapi.Inbox, request Requests) {
	first := file(t, in, First, "m1", request)
	again := file(t, in, First, "m1", request)
	if again.TaskID != first.TaskID || again.Subject != first.Subject || !again.Replay {
		t.Errorf("replay = %+v, want task %s on %+v marked Replay", again, first.TaskID, first.Subject)
	}
	if first.Replay {
		t.Error("the first filing is marked Replay")
	}
	if other := file(t, in, Second, "m1", request); other.TaskID == first.TaskID || other.Replay {
		t.Errorf("the same message id from another principal is a new filing: %+v", other)
	}
}

func scoped(t *testing.T, in a2aapi.Inbox, request Requests) {
	ctx := context.Background()
	filed := file(t, in, First, "m1", request)
	got, err := in.Find(ctx, First, filed.TaskID)
	if err != nil || got.TaskID != filed.TaskID || got.Subject != filed.Subject || !got.At.Equal(filed.At) {
		t.Errorf("Find by the filer = %+v, %v, want %+v", got, err, filed)
	}
	if _, err := in.Find(ctx, Second, filed.TaskID); !errors.Is(err, a2aapi.ErrTaskNotFound) {
		t.Errorf("Find by another principal = %v, want ErrTaskNotFound", err)
	}
	if _, err := in.Find(ctx, First, uuid.New()); !errors.Is(err, a2aapi.ErrTaskNotFound) {
		t.Errorf("Find of an unknown id = %v, want ErrTaskNotFound", err)
	}
}
