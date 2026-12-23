package gate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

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
	token := uuid.New()
	if err := g.store.Claim(ctx, id, by.ID, note, now, token); err != nil {
		if iv, err = g.claimed(ctx, id, token, err); err != nil {
			return Intervention{}, err
		}
		return g.settle(ctx, iv)
	}
	iv.DecidedBy, iv.DecisionNote, iv.DecidedAt, iv.ClaimToken = by.ID, note, &now, token
	return g.settle(ctx, iv)
}

// settle runs iv, our confirmed claim, unless it must not run: a row no longer pending was failed
// by ExpireDue and is returned as recorded, and a claim confirmed after DecidedAt plus the grace
// less ExecuteTimeout could still be running when ExpireDue fails the row, so it is failed here
// as late. Either way nothing runs.
func (g *Gate) settle(ctx context.Context, iv Intervention) (Intervention, error) {
	if iv.Status != StatusPending {
		return iv, nil
	}
	if !g.clock.Now().Before(iv.DecidedAt.Add(ApprovalGrace - ExecuteTimeout)) {
		ctx = context.WithoutCancel(ctx)
		done, err := g.complete(ctx, iv.ID, Completion{Status: StatusFailed, Outcome: LateOutcome, At: g.clock.Now().UTC()})
		if errors.Is(err, ErrNotPending) {
			return g.recorded(ctx, iv.ID, err)
		}
		return done, err
	}
	return g.carryOut(ctx, iv)
}

// claimed settles a Claim that returned claimErr. A refusal the store gave (not pending, expired,
// not found, invalid) is final. Any other error may be a lost reply after the commit, so the row
// is re-read on a context the request cannot cancel: the row carrying our token is ours to run;
// one claimed by another call is ErrNotPending; one still unclaimed, or unreadable, returns
// claimErr (an unreadable row stays claimed and ExpireDue fails it; see SECURITY.md).
func (g *Gate) claimed(ctx context.Context, id uuid.UUID, token uuid.UUID, claimErr error) (Intervention, error) {
	if errors.Is(claimErr, ErrNotPending) || errors.Is(claimErr, ErrExpired) ||
		errors.Is(claimErr, ErrNotFound) || errors.Is(claimErr, ErrInvalid) {
		return Intervention{}, claimErr
	}
	ctx = context.WithoutCancel(ctx)
	for attempt := 0; attempt < completeAttempts; attempt++ {
		if attempt > 0 {
			time.Sleep(g.completeBackoff[min(attempt-1, len(g.completeBackoff)-1)])
		}
		iv, err := g.store.Get(ctx, id)
		switch {
		case err != nil:
			continue
		case iv.ClaimToken == token:
			return iv, nil
		case iv.DecidedBy != "":
			return Intervention{}, ErrNotPending
		}
		return Intervention{}, claimErr
	}
	return Intervention{}, claimErr
}

// carryOut runs a claimed intervention and records the result. A canceled request does not stop
// the record, but a process exit during Execute does: it leaves the row claimed and pending, and
// ExpireDue fails it as interrupted. A failed Complete is retried, so a store hiccup after the
// action ran does not mark it interrupted.
func (g *Gate) carryOut(ctx context.Context, iv Intervention) (Intervention, error) {
	ctx = context.WithoutCancel(ctx)
	execCtx, cancel := context.WithTimeout(ctx, ExecuteTimeout)
	defer cancel()
	status, outcome, args := g.execute(execCtx, iv)
	// The outcome carries error text from the kind and the systems it calls: make it storable.
	outcome = Cut(Scrub(outcome), MaxOutcomeLen)
	c := Completion{Status: status, Outcome: outcome, At: g.clock.Now().UTC(), Args: args}
	return g.complete(ctx, iv.ID, c)
}

// complete records c, retrying a store error that is not about the row or the completion. An
// ErrNotPending on a later attempt may mean an earlier one committed and lost its reply: the row
// is re-read, and one that is no longer pending is the recorded result.
func (g *Gate) complete(ctx context.Context, id uuid.UUID, c Completion) (Intervention, error) {
	var (
		iv  Intervention
		err error
	)
	for attempt := 0; attempt < completeAttempts; attempt++ {
		if attempt > 0 {
			time.Sleep(g.completeBackoff[min(attempt-1, len(g.completeBackoff)-1)])
		}
		iv, err = g.store.Complete(ctx, id, c)
		switch {
		case err == nil, errors.Is(err, ErrNotFound), errors.Is(err, ErrInvalid):
			return iv, err
		case errors.Is(err, ErrNotPending):
			if attempt == 0 {
				return iv, err
			}
			return g.recorded(ctx, id, err)
		}
	}
	return iv, err
}

// recorded is the row a lost-reply Complete committed, or notPending when the row is still pending.
func (g *Gate) recorded(ctx context.Context, id uuid.UUID, notPending error) (Intervention, error) {
	iv, err := g.store.Get(ctx, id)
	if err != nil || iv.Status == StatusPending {
		return Intervention{}, notPending
	}
	return iv, nil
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
	if why := g.stillPermitted(kind, iv); why != "" {
		return StatusRefused, why, nil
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

// stillPermitted re-applies, at approval, the proposer's allow-list and the kind's own check, which
// may have changed since the proposal. It says why the action is no longer permitted, or "". The
// bounds, duplicate and rate checks are not repeated: the row itself would fail them.
func (g *Gate) stillPermitted(kind ActionKind, iv Intervention) string {
	if why := g.notAllowed(iv.ProposedBy, iv.Kind); why != "" {
		return why
	}
	return kind.Check(Proposal{
		Kind: iv.Kind, Subject: iv.Subject, Reason: iv.Reason, Evidence: iv.Evidence,
		Expect: iv.Expect, Args: iv.Args, ClientKey: iv.ClientKey,
	})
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
