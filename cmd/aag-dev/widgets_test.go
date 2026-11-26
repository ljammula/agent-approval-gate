package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

func TestOnlyWidgetsThatAreOnMakeStuckAlerts(t *testing.T) {
	w := newWidgets(time.Unix(0, 0), "w3", "w1")
	w.byID["w2"] = widget{state: stateOff}
	alerts, err := w.Open(context.Background())
	if err != nil || len(alerts) != 2 || alerts[0].Subject.ID != "w1" || alerts[1].Subject.ID != "w3" ||
		alerts[0].Kind != "stuck" || alerts[0].Priority != 5 || string(alerts[0].Payload) != `{"state":"on"}` {
		t.Errorf("Open = %+v, %v; want w1 and w3 as stuck alerts of priority 5", alerts, err)
	}
}

func TestResetSwitchesAWidgetOffAndRefusesWhenAlreadyOff(t *testing.T) {
	w := newWidgets(time.Unix(0, 0), "w1")
	a := resetAction{w: w}
	ctx := context.Background()
	iv := gate.Intervention{Subject: gate.Subject{Kind: "widget", ID: "w1"}}
	seen, err := a.Current(ctx, gate.Proposal{Subject: iv.Subject})
	if err != nil || seen["state"] != "on" {
		t.Fatalf("Current = %v, %v", seen, err)
	}
	if err := a.Execute(ctx, iv, seen, "p1"); err != nil {
		t.Fatalf("Execute = %v", err)
	}
	if err := a.Execute(ctx, iv, seen, "p1"); !errors.Is(err, gate.ErrMoveRefused) || err.Error() != "widget is already off" {
		t.Errorf("second Execute = %v, want a refusal", err)
	}
	if _, err := a.Anchor(ctx, gate.Proposal{Subject: gate.Subject{Kind: "widget", ID: "nope"}}); !errors.Is(err, gate.ErrSubjectNotFound) {
		t.Errorf("Anchor unknown = %v, want ErrSubjectNotFound", err)
	}
	if why := a.Check(gate.Proposal{Subject: gate.Subject{Kind: "gadget", ID: "x"}}); why != "reset applies to a widget" {
		t.Errorf("Check = %q", why)
	}
}

func TestGetWidgetReadsStateAndRefusesAnUnknownWidget(t *testing.T) {
	w := newWidgets(time.Unix(0, 0), "w1")
	tool := getWidget(w)
	out, err := tool.Handle(context.Background(), gate.Principal{}, []byte(`{"id":"w1"}`))
	if got, ok := out.(map[string]string); err != nil || !ok || got["id"] != "w1" || got["state"] != "on" {
		t.Fatalf("Handle w1 = %v, %v", out, err)
	}
	if _, err := tool.Handle(context.Background(), gate.Principal{}, []byte(`{"id":"nope"}`)); !errors.Is(err, gate.ErrSubjectNotFound) {
		t.Errorf("Handle nope = %v, want ErrSubjectNotFound", err)
	}
}
