package outcome

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// Service opens an outcome for each executed action and settles it at its deadline.
type Service struct {
	gate  Gate
	store Store
	clock Clock
	kinds map[gate.Kind]gate.ActionKind

	// Lookback is how far back (by creation time) the sweep looks for executed interventions.
	Lookback time.Duration
	// Grace is how long after its deadline a goal may still be checked.
	Grace time.Duration
}

// New builds the sweep over the gate's store, the outcome store, a clock and the action kinds.
func New(g Gate, store Store, clk Clock, kinds []gate.ActionKind) *Service {
	s := &Service{gate: g, store: store, clock: clk, kinds: map[gate.Kind]gate.ActionKind{}, Lookback: DefaultLookback, Grace: DefaultGrace}
	for _, k := range kinds {
		s.kinds[k.Name()] = k
	}
	return s
}

// Sweep opens an outcome for each recently executed intervention that has none, then settles the
// outcomes whose deadline has come. It is safe to run twice, or from two processes at once: a
// store's first Open and first Settle win.
func (s *Service) Sweep(ctx context.Context) error {
	now := s.clock.Now().UTC().Truncate(time.Microsecond) // the precision the stores keep
	opened := s.openNew(ctx, now)
	return errors.Join(opened, s.settleDue(ctx, now))
}

// Run sweeps now and then every interval until ctx ends, logging what a sweep returns.
func (s *Service) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
			slog.Error("outcome sweep", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// openNew records an outcome for every executed intervention of the lookback window that has none.
func (s *Service) openNew(ctx context.Context, now time.Time) error {
	// Filter.Since keeps rows by CreatedAt, not ExecutedAt: an action approved long after it was
	// proposed can fall outside the window, so Lookback must exceed the gate's approval TTL.
	ivs, err := s.gate.List(ctx, gate.Filter{Status: gate.StatusExecuted, Since: now.Add(-s.Lookback), Limit: gate.MaxList})
	if err != nil {
		return err
	}
	if len(ivs) == gate.MaxList {
		slog.Warn("outcome sweep: the executed list was full; older executed interventions may not get an outcome", "limit", gate.MaxList)
	}
	ids := make([]uuid.UUID, len(ivs))
	for i, iv := range ivs {
		ids[i] = iv.ID
	}
	known, err := s.store.Known(ctx, ids)
	if err != nil {
		return err
	}
	var errs []error
	for _, iv := range ivs {
		if known[iv.ID] {
			continue
		}
		if err := s.open(ctx, iv, now); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// open stores the outcome of one executed intervention: pending when its kind declares a goal,
// no_goal (settled at once) when it does not. A Goal that fails leaves it for the next sweep.
func (s *Service) open(ctx context.Context, iv gate.Intervention, now time.Time) error {
	o := Outcome{InterventionID: iv.ID, Kind: iv.Kind, Subject: iv.Subject, Status: StatusNoGoal, ExecutedAt: executedAt(iv, now)}
	if w, ok := s.kinds[iv.Kind].(Watched); ok {
		name, deadline, has, err := w.Goal(ctx, iv)
		if err != nil {
			return err
		}
		if has {
			o.Goal, o.Status, o.Deadline = name, StatusPending, &deadline
		}
	}
	if o.Status == StatusNoGoal {
		o.SettledAt = &now
	}
	_, err := s.store.Open(ctx, o)
	return err
}

func executedAt(iv gate.Intervention, now time.Time) time.Time {
	if iv.ExecutedAt != nil {
		return *iv.ExecutedAt
	}
	return now
}

// settleDue evaluates every outcome whose deadline has come, once.
func (s *Service) settleDue(ctx context.Context, now time.Time) error {
	due, err := s.store.Due(ctx, now, MaxList)
	if err != nil {
		return err
	}
	var errs []error
	for _, o := range due {
		set, ok := s.evaluate(ctx, o, now)
		if !ok {
			continue
		}
		if _, err := s.store.Settle(ctx, o.InterventionID, set); err != nil && !errors.Is(err, ErrSettled) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// evaluate decides how a due outcome ends. ok is false when it stays pending to be retried.
func (s *Service) evaluate(ctx context.Context, o Outcome, now time.Time) (Settlement, bool) {
	if now.After(o.Deadline.Add(s.Grace)) {
		return unknown(ReasonCheckedLate, now), true
	}
	iv, err := s.gate.Get(ctx, o.InterventionID)
	if err != nil {
		return s.readFailed(o, now, err)
	}
	kind, w := s.kinds[iv.Kind], s.watched(iv.Kind)
	if w == nil {
		return unknown(ReasonKindGone, now), true
	}
	readCtx, cancel := context.WithTimeout(ctx, gate.ExecuteTimeout)
	defer cancel()
	seen, err := kind.Current(readCtx, gate.Proposal{
		Kind: iv.Kind, Subject: iv.Subject, Reason: iv.Reason, Evidence: iv.Evidence,
		Expect: iv.Expect, Args: iv.Args, ClientKey: iv.ClientKey,
	})
	switch {
	case errors.Is(err, gate.ErrSubjectNotFound):
		return unknown(ReasonSubjectGone, now), true
	case err != nil:
		return s.readFailed(o, now, err)
	}
	status := StatusMissed
	if w.Reached(iv, seen) {
		status = StatusMet
	}
	return Settlement{Status: status, At: *o.Deadline}, true
}

// watched is the registered kind with that name when it still declares goals, or nil.
func (s *Service) watched(k gate.Kind) Watched {
	w, _ := s.kinds[k].(Watched)
	return w
}

func unknown(r Reason, now time.Time) Settlement {
	return Settlement{Status: StatusUnknown, Reason: r, At: now}
}

// readFailed leaves a due outcome pending to be read again, until its grace is used up.
func (s *Service) readFailed(o Outcome, now time.Time, err error) (Settlement, bool) {
	slog.Warn("outcome sweep: reading the subject failed", "intervention", o.InterventionID, "err", err)
	if now.Before(o.Deadline.Add(s.Grace)) {
		return Settlement{}, false
	}
	return unknown(ReasonReadFailed, now), true
}
