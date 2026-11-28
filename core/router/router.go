package router

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// Router hands each alert to the agent that owns its kind, and each scheduled kind to its owner
// once per period, within the agent's budget.
type Router struct {
	tasks  TaskStore
	alerts Alerts
	clock  Clock
	reg    Registry
	perHr  int
}

// New builds the router for the agents of reg. tasksPerHour below 1 is DefaultTasksPerHour.
func New(tasks TaskStore, alerts Alerts, clk Clock, reg Registry, tasksPerHour int) (*Router, error) {
	if err := reg.validate(); err != nil {
		return nil, err
	}
	if tasksPerHour < 1 {
		tasksPerHour = DefaultTasksPerHour
	}
	return &Router{tasks: tasks, alerts: alerts, clock: clk, reg: reg, perHr: tasksPerHour}, nil
}

// authorize says why by may not act for agent: gate.ErrNoPrincipal, ErrNotThisAgent. An agent's
// principal ID is its name.
func authorize(by gate.Principal, agent string) error {
	if err := RequireAgent(by); err != nil {
		return err
	}
	if by.ID != agent {
		return ErrNotThisAgent
	}
	return nil
}

// Claim gives the agent its next task, or nil when there is none or its budget is used. See
// Candidates for the ranking. gate.ErrNoPrincipal, ErrNotThisAgent, ErrUnknownAgent, and an error
// of the alert source or the store.
func (r *Router) Claim(ctx context.Context, by gate.Principal, agent string) (*Task, error) {
	if err := authorize(by, agent); err != nil {
		return nil, err
	}
	if _, ok := r.reg.Owners[agent]; !ok {
		return nil, ErrUnknownAgent
	}
	now := r.clock.Now().UTC()
	// Scheduled periods first, before the alert source is asked: an outage there must not stop them.
	if task, done, err := r.claimFirst(ctx, ScheduledCandidates(agent, r.reg, now), now); done {
		return task, err
	}
	open, err := r.alerts.Open(ctx)
	if err != nil {
		return nil, err
	}
	task, _, err := r.claimFirst(ctx, AlertCandidates(agent, r.reg, open, now), now)
	return task, err
}

// claimFirst claims the first candidate that is neither a duplicate nor refused by the store as
// unstorable. done is false when every candidate was skipped (or there were none).
func (r *Router) claimFirst(ctx context.Context, cs []Candidate, now time.Time) (*Task, bool, error) {
	for _, c := range cs {
		if task, done, err := r.claim(ctx, c, now); done {
			return task, true, err
		}
	}
	return nil, false, nil
}

// claim records c. done is false when c duplicates a task or the store refuses it
// (ErrUnstorableTask) and the next candidate may be tried;
// otherwise the caller returns task (nil when the agent is over budget) and err.
func (r *Router) claim(ctx context.Context, c Candidate, now time.Time) (task *Task, done bool, err error) {
	t := c.Task
	t.ID = uuid.New()
	lim := ClaimLimits{DedupeSince: now.Add(-c.DedupeWindow), BudgetSince: now.Add(-BudgetWindow), Budget: r.perHr}
	switch res, err := r.tasks.ClaimTask(ctx, t, lim); {
	case errors.Is(err, ErrUnstorableTask):
		return nil, false, nil
	case err != nil:
		return nil, true, err
	case res == Claimed:
		return &t, true, nil
	case res == OverBudget:
		return nil, true, nil
	}
	return nil, false, nil
}

// Finish records how the agent ended its task. ErrBadOutcome, ErrNoteTooLong,
// gate.ErrNoPrincipal, ErrNotThisAgent (a person), ErrTaskNotFound (no such task, or it is
// another agent's: the two look alike, so an agent cannot probe for task ids), ErrAlreadyFinished.
func (r *Router) Finish(ctx context.Context, by gate.Principal, id uuid.UUID, outcome Outcome, note string) error {
	if err := RequireAgent(by); err != nil {
		return err
	}
	if !outcome.Valid() {
		return ErrBadOutcome
	}
	if utf8.RuneCountInString(note) > MaxTaskNoteLen {
		return ErrNoteTooLong
	}
	info, err := r.tasks.Info(ctx, id)
	if err != nil {
		return err
	}
	if info.Agent != by.ID {
		return ErrTaskNotFound
	}
	return r.tasks.FinishTask(ctx, id, outcome, gate.Scrub(note), r.clock.Now().UTC())
}
