package main

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/outcome"
	"github.com/ljammula/agent-approval-gate/core/router"
)

// The demo system: widgets that are on or off, one alert kind and one action kind. It is not part
// of the core; it stands in for the business system a real example brings.
const (
	widgetKind  = "widget"
	stuckKind   = "stuck"
	resetKind   = gate.Kind("reset")
	stuckPrio   = 5
	stateOn     = "on"
	stateOff    = "off"
	stateKey    = "state"
	resetRefuse = "widget is already off"
	// resetGoalWindow is how long after a reset the widget must read as off.
	resetGoalWindow = time.Minute
)

type widget struct {
	state string
	since time.Time
}

// widgets is the in-memory demo system.
type widgets struct {
	mu   sync.Mutex
	byID map[string]widget
}

func newWidgets(now time.Time, on ...string) *widgets {
	w := &widgets{byID: map[string]widget{}}
	for _, id := range on {
		w.byID[id] = widget{state: stateOn, since: now}
	}
	return w
}

// Open lists every widget in state "on" as a "stuck" alert of priority 5, by widget id.
func (w *widgets) Open(context.Context) ([]router.AlertRef, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ids := make([]string, 0, len(w.byID))
	for id := range w.byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var alerts []router.AlertRef
	for _, id := range ids {
		if w.byID[id].state != stateOn {
			continue
		}
		payload, _ := json.Marshal(map[string]string{stateKey: stateOn})
		alerts = append(alerts, router.AlertRef{
			Kind: stuckKind, Subject: gate.Subject{Kind: widgetKind, ID: id},
			Payload: payload, Priority: stuckPrio, OpenedAt: w.byID[id].since,
		})
	}
	return alerts, nil
}

// resetAction is the demo's one action kind: switch a widget that is on to off.
type resetAction struct{ w *widgets }

var (
	_ gate.ActionKind = resetAction{}
	_ outcome.Watched = resetAction{}
)

func (resetAction) Name() gate.Kind { return resetKind }

func (resetAction) Check(p gate.Proposal) string {
	if p.Subject.Kind != widgetKind {
		return "reset applies to a widget"
	}
	return ""
}

func (a resetAction) Anchor(_ context.Context, p gate.Proposal) (gate.Proposal, error) {
	if _, err := a.read(p.Subject.ID); err != nil {
		return p, err
	}
	return p, nil
}

func (a resetAction) Current(_ context.Context, p gate.Proposal) (gate.Observed, error) {
	state, err := a.read(p.Subject.ID)
	if err != nil {
		return nil, err
	}
	return gate.Observed{stateKey: state}, nil
}

func (a resetAction) Execute(_ context.Context, iv gate.Intervention, _ gate.Observed, _ string) error {
	a.w.mu.Lock()
	defer a.w.mu.Unlock()
	cur, ok := a.w.byID[iv.Subject.ID]
	switch {
	case !ok:
		return gate.ErrSubjectNotFound
	case cur.state == stateOff:
		return gate.Refused(resetRefuse)
	}
	a.w.byID[iv.Subject.ID] = widget{state: stateOff, since: cur.since}
	return nil
}

// Goal is that the widget is off a minute after the reset.
func (resetAction) Goal(_ context.Context, iv gate.Intervention) (string, time.Time, bool, error) {
	if iv.ExecutedAt == nil {
		return "", time.Time{}, false, nil
	}
	return "widget is off", iv.ExecutedAt.Add(resetGoalWindow), true, nil
}

// Reached says whether the widget read as off.
func (resetAction) Reached(_ gate.Intervention, seen gate.Observed) bool {
	return seen[stateKey] == stateOff
}

func (a resetAction) read(id string) (string, error) {
	a.w.mu.Lock()
	defer a.w.mu.Unlock()
	cur, ok := a.w.byID[id]
	if !ok {
		return "", gate.ErrSubjectNotFound
	}
	return cur.state, nil
}
