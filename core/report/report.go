package report

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/router"
)

// Reports takes the reports agents submit and the acknowledgements people give them.
type Reports struct {
	tasks Tasks
	store Store
	clock Clock
}

// New builds the report rules over the task log, the report store and a clock.
func New(tasks Tasks, store Store, clk Clock) *Reports {
	return &Reports{tasks: tasks, store: store, clock: clk}
}

// Submit stores the report of the caller's task. gate.ErrNoPrincipal, router.ErrNotThisAgent (a
// person), router.ErrTaskNotFound (no such task, or it is another agent's), gate.ErrInvalid (out of
// bounds). A second report for the task returns the first, unchanged.
func (r *Reports) Submit(ctx context.Context, by gate.Principal, taskID uuid.UUID, title, body string, evidence []string) (Report, error) {
	if err := router.RequireAgent(by); err != nil {
		return Report{}, err
	}
	info, err := r.tasks.Info(ctx, taskID)
	if err != nil {
		return Report{}, err
	}
	if info.Agent != by.ID {
		return Report{}, router.ErrTaskNotFound
	}
	if err := check(title, body, evidence); err != nil {
		return Report{}, err
	}
	return r.store.SaveReport(ctx, Report{
		ID: uuid.New(), TaskID: taskID, Agent: info.Agent, Subject: info.Subject, Title: title, Body: body,
		Evidence: slices.Clone(evidence), CreatedAt: r.clock.Now().UTC(),
	})
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", gate.ErrInvalid, fmt.Sprintf(format, args...))
}

// check says whether the report's text is valid text within bounds: gate.ErrInvalid.
func check(title, body string, evidence []string) error {
	switch {
	case !text(title, MaxTitleLen):
		return invalid("title must be valid text of 1 to %d characters", MaxTitleLen)
	case !text(body, MaxBodyLen):
		return invalid("body must be valid text of 1 to %d characters", MaxBodyLen)
	case len(evidence) < 1 || len(evidence) > gate.MaxEvidence:
		return invalid("evidence must have 1 to %d items", gate.MaxEvidence)
	case slices.ContainsFunc(evidence, func(e string) bool { return !text(e, gate.MaxEvidenceLen) }):
		return invalid("each evidence item must be valid text of 1 to %d characters", gate.MaxEvidenceLen)
	}
	return nil
}

// text says whether s is storable, not blank, and at most limit runes.
func text(s string, limit int) bool {
	return gate.Storable(s) && strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= limit
}

// Get returns one report: ErrReportNotFound.
func (r *Reports) Get(ctx context.Context, id uuid.UUID) (Report, error) {
	return r.store.GetReport(ctx, id)
}

// List returns reports, newest first. A Limit outside 1..MaxList is MaxList.
func (r *Reports) List(ctx context.Context, f Filter) ([]Report, error) {
	if f.Limit < 1 || f.Limit > MaxList {
		f.Limit = MaxList
	}
	return r.store.ListReports(ctx, f)
}

// Ack records that a person read the report. gate.ErrNoPrincipal, gate.ErrAgentDecider for an
// agent, gate.ErrInvalid for a note that is not valid text of at most MaxNoteLen characters,
// ErrReportNotFound, ErrAlreadyAcked.
func (r *Reports) Ack(ctx context.Context, by gate.Principal, id uuid.UUID, note string) (Report, error) {
	switch {
	case by.ID == "":
		return Report{}, gate.ErrNoPrincipal
	case by.Role != gate.RolePerson:
		return Report{}, gate.ErrAgentDecider
	}
	note = strings.TrimSpace(note)
	if !gate.Storable(note) || utf8.RuneCountInString(note) > MaxNoteLen {
		return Report{}, invalid("note must be valid text of at most %d characters", MaxNoteLen)
	}
	return r.store.AckReport(ctx, id, by.ID, note, r.clock.Now().UTC())
}
