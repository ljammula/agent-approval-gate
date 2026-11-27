package gate

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
)

// Approve records a person's yes and carries the action out: it re-reads the subject, refuses on
// any mismatch with what the proposer saw, and has the kind act. The returned intervention is
// executed, refused or failed.
func (g *Gate) Approve(ctx context.Context, id uuid.UUID, by Principal, note string) (Intervention, error) {
	ctx, span := startSpan(ctx, "gate.approve", attribute.String(attrIntervention, id.String()))
	iv, err := g.approve(ctx, id, by, note)
	endSpan(span, iv, err)
	return iv, err
}

func (g *Gate) approve(ctx context.Context, id uuid.UUID, by Principal, note string) (Intervention, error) {
	iv, err := g.decidable(ctx, id, by)
	if err != nil {
		return Intervention{}, err
	}
	note = strings.TrimSpace(note)
	if err := checkNote(note); err != nil {
		return Intervention{}, err
	}
	now := g.clock.Now().UTC()
	if err := g.store.Claim(ctx, id, by.ID, note, now); err != nil {
		return Intervention{}, err
	}
	iv.DecidedBy, iv.DecisionNote, iv.DecidedAt = by.ID, note, &now
	return g.carryOut(ctx, iv)
}

// carryOut runs a claimed intervention and records the result, even when the request was
// canceled. A crash between the claim and the record leaves the row claimed and pending, which
// ExpireDue fails as interrupted.
func (g *Gate) carryOut(ctx context.Context, iv Intervention) (Intervention, error) {
	ctx = context.WithoutCancel(ctx)
	execCtx, cancel := context.WithTimeout(ctx, ExecuteTimeout)
	defer cancel()
	status, outcome, args := g.execute(execCtx, iv)
	// The outcome carries error text from the kind and the systems it calls: make it storable.
	outcome = Cut(Scrub(outcome), MaxOutcomeLen)
	c := Completion{Status: status, Outcome: outcome, At: g.clock.Now().UTC(), Args: args}
	return g.store.Complete(ctx, iv.ID, c)
}

// needPrincipal rejects a principal without an id: a decision or proposal must name who made it.
func needPrincipal(by Principal) error {
	if strings.TrimSpace(by.ID) == "" {
		return ErrNoPrincipal
	}
	return nil
}

// decidable returns the pending intervention a decider may act on, or why it cannot: who may
// decide (a person who is neither the proposer nor an agent principal), then ErrNotFound,
// ErrExpired (its time ran out; the row becomes expired) and ErrNotPending.
func (g *Gate) decidable(ctx context.Context, id uuid.UUID, by Principal) (Intervention, error) {
	if err := needPrincipal(by); err != nil {
		return Intervention{}, err
	}
	if by.Role != RolePerson {
		return Intervention{}, ErrAgentDecider
	}
	iv, err := g.store.Get(ctx, id)
	if err != nil {
		return Intervention{}, err
	}
	if iv.ProposedBy == by.ID {
		return Intervention{}, ErrSelfApproval
	}
	if _, isAgent := g.allow[by.ID]; isAgent {
		return Intervention{}, ErrAgentDecider
	}
	now := g.clock.Now()
	switch {
	case iv.Status == StatusExpired:
		return Intervention{}, ErrExpired
	case iv.Status != StatusPending || iv.DecidedBy != "":
		return Intervention{}, ErrNotPending
	case !now.Before(iv.ExpiresAt):
		if err := g.store.ExpireDue(ctx, now); err != nil {
			return Intervention{}, err
		}
		return Intervention{}, ErrExpired
	}
	return iv, nil
}

// execute reads the subject, compares it with what the proposer saw and has the kind act. It
// reports the final status, the outcome text and, when executed, the arguments.
func (g *Gate) execute(ctx context.Context, iv Intervention) (Status, string, map[string]any) {
	kind, ok := g.kinds[iv.Kind]
	if !ok {
		return StatusRefused, fmt.Sprintf("unknown action kind %q", iv.Kind), nil
	}
	seen, status, outcome := g.recheck(ctx, kind, iv)
	if status != "" {
		return status, outcome, nil
	}
	ctx, span := startSpan(ctx, "gate.execute", describe(iv)...)
	status, outcome = act(ctx, kind, iv, seen)
	span.SetAttributes(attribute.String(attrStatus, string(status)))
	span.End()
	if status != StatusExecuted {
		return status, outcome, nil
	}
	return status, outcome, iv.Args
}

// recheck reads the subject and compares it with what the proposer saw. A status other than ""
// is the final one, with its outcome text.
func (g *Gate) recheck(ctx context.Context, kind ActionKind, iv Intervention) (Observed, Status, string) {
	ctx, span := startSpan(ctx, "gate.recheck", describe(iv)...)
	defer span.End()
	seen, err := kind.Current(ctx, Proposal{
		Kind: iv.Kind, Subject: iv.Subject, Reason: iv.Reason, Evidence: iv.Evidence,
		Expect: iv.Expect, Args: iv.Args, ClientKey: iv.ClientKey,
	})
	status, outcome := recheckResult(iv, seen, err)
	if status != "" {
		span.SetAttributes(attribute.String(attrStatus, string(status)))
	}
	return seen, status, outcome
}

func recheckResult(iv Intervention, seen Observed, err error) (Status, string) {
	switch {
	case errors.Is(err, ErrSubjectNotFound):
		return StatusRefused, err.Error()
	case err != nil:
		return StatusFailed, "reading the subject: " + err.Error()
	}
	if why := mismatch(iv.Expect, seen); why != "" {
		return StatusRefused, why
	}
	return "", ""
}

// act has the kind carry out the action.
func act(ctx context.Context, kind ActionKind, iv Intervention, seen Observed) (Status, string) {
	switch err := kind.Execute(ctx, iv, seen, iv.DecidedBy); {
	case errors.Is(err, ErrMoveRefused):
		return StatusRefused, err.Error()
	case err != nil:
		return StatusFailed, err.Error()
	}
	return StatusExecuted, "ok"
}
