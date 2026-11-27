package gate_test

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// record installs an in-memory tracer provider for the test and returns what it collects.
func record(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(prev) })
	return exp
}

func byName(spans tracetest.SpanStubs, name string) (tracetest.SpanStub, bool) {
	for _, s := range spans {
		if s.Name == name {
			return s, true
		}
	}
	return tracetest.SpanStub{}, false
}

func TestApproveSpansNestRecheckAndExecuteUnderApprove(t *testing.T) {
	exp := record(t)
	e := newEnv(t)
	iv := e.pending("k")
	if _, err := e.approve(iv.ID, person, "ok"); err != nil {
		t.Fatal(err)
	}
	spans := exp.GetSpans()
	approve, ok := byName(spans, "gate.approve")
	if !ok {
		t.Fatal("no gate.approve span")
	}
	for _, name := range []string{"gate.recheck", "gate.execute"} {
		child, ok := byName(spans, name)
		if !ok || child.Parent.SpanID() != approve.SpanContext.SpanID() {
			t.Errorf("%s: found %v, parent %v, want child of approve %v", name, ok, child.Parent.SpanID(), approve.SpanContext.SpanID())
		}
	}
	if _, ok := byName(spans, "gate.propose"); !ok {
		t.Error("no gate.propose span")
	}
}

func TestSpansCarryIDsAndEnumsNeverContent(t *testing.T) {
	exp := record(t)
	e := newEnv(t)
	p := proposal("k")
	p.Reason = "secret-reason-text"
	p.Evidence = []string{"secret-evidence-text"}
	iv := e.propose(p)
	if _, err := e.approve(iv.ID, person, "secret-note-text"); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{
		"aag.intervention_id": true, "aag.kind": true, "aag.status": true,
		"aag.subject_kind": true, "aag.proposed_by": true, "aag.decided_by": true,
	}
	for _, s := range exp.GetSpans() {
		for _, a := range s.Attributes {
			if !allowed[string(a.Key)] {
				t.Errorf("%s has attribute %s", s.Name, a.Key)
			}
			v := a.Value.Emit()
			if strings.Contains(v, "secret") || strings.Contains(v, "soft") {
				t.Errorf("%s attribute %s = %q holds content", s.Name, a.Key, v)
			}
		}
	}
	approve, _ := byName(exp.GetSpans(), "gate.approve")
	if !hasAttr(approve, "aag.intervention_id", iv.ID.String()) || !hasAttr(approve, "aag.status", "executed") {
		t.Errorf("approve attributes = %v", approve.Attributes)
	}
}

func hasAttr(s tracetest.SpanStub, key, want string) bool {
	for _, a := range s.Attributes {
		if string(a.Key) == key && a.Value.Emit() == want {
			return true
		}
	}
	return false
}

func TestRejectIsOneSpanAndAnErrorIsRecordedByItsSentence(t *testing.T) {
	exp := record(t)
	e := newEnv(t)
	iv := e.pending("k")
	if _, err := e.gate.Reject(context.Background(), iv.ID, person, "no"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.gate.Reject(context.Background(), iv.ID, person, "again"); err == nil {
		t.Fatal("second reject succeeded")
	}
	var rejects int
	for _, s := range exp.GetSpans() {
		if s.Name != "gate.reject" {
			continue
		}
		rejects++
		if s.Status.Code == 1 && s.Status.Description != gate.ErrNotPending.Error() {
			t.Errorf("error status %q, want %q", s.Status.Description, gate.ErrNotPending)
		}
	}
	if rejects != 2 {
		t.Errorf("%d gate.reject spans, want 2", rejects)
	}
}
