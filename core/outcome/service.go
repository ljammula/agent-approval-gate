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
	// Grace is how long after its deadline a goal may still be read: a read may begin within it,
	// but met or missed is recorded only when the read also ends within it. Keep it above the sweep
	// interval, or a goal whose sweep falls in the gap is never read.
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
// store's first Open and first Settle win. When ctx ends it stops and settles nothing more.
func (s *Service) Sweep(ctx context.Context) error {
	now := s.now()
	opened := s.openNew(ctx, now)
	return errors.Join(opened, s.settleDue(ctx, now))
}

// now is the clock's time at the precision the stores keep.
func (s *Service) now() time.Time { return s.clock.Now().UTC().Truncate(time.Microsecond) }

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
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.guardOpen(ctx, iv, now); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// guardOpen opens one outcome; a panic in a kind is logged and the intervention is left for the
// next sweep, so one bad kind cannot stop the sweep or the server.
func (s *Service) guardOpen(ctx context.Context, iv gate.Intervention, now time.Time) error {
	defer recoverSweep("open", iv.ID)
	return s.open(ctx, iv, now)
}

// recoverSweep is deferred to turn a panic into a log line.
func recoverSweep(op string, id uuid.UUID) {
	if r := recover(); r != nil {
		slog.Error("outcome sweep: panic", "op", op, "intervention", id, "panic", r)
	}
}

// open stores the outcome of one executed intervention: pending when its kind declares a goal,
// no_goal (settled at once) when it does not, unknown/bad_goal when its deadline is unusable,
// unknown/subject_gone when its subject is gone before the goal could be set. Any other
// Goal error leaves it for the next sweep.
func (s *Service) open(ctx context.Context, iv gate.Intervention, now time.Time) error {
	o := Outcome{InterventionID: iv.ID, Kind: iv.Kind, Subject: iv.Subject, Status: StatusNoGoal, ExecutedAt: executedAt(iv, now), SettledAt: &now}
	if w, ok := s.kinds[iv.Kind].(Watched); ok {
		name, deadline, has, err := w.Goal(ctx, iv)
		switch {
		case errors.Is(err, gate.ErrSubjectNotFound):
			// The subject is gone, so no goal can be set or read: record that at once.
			o.Status, o.Reason = StatusUnknown, ReasonSubjectGone
		case err != nil:
			return err
		case has:
			applyGoal(&o, name, deadline)
		}
	}
	_, err := s.store.Open(ctx, o)
	return err
}

// applyGoal makes o pending with the goal's deadline, or unknown/bad_goal when the deadline is
// zero or not after the action; the bad deadline is not stored.
func applyGoal(o *Outcome, name string, deadline time.Time) {
	o.Goal = name
	if deadline.IsZero() || !deadline.After(o.ExecutedAt) {
		slog.Warn("outcome sweep: a goal has no usable deadline", "intervention", o.InterventionID, "kind", o.Kind)
		o.Status, o.Reason = StatusUnknown, ReasonBadGoal
		return
	}
	o.Status, o.SettledAt = StatusPending, nil
	deadline = deadline.UTC().Truncate(time.Microsecond)
	o.Deadline = &deadline
}

func executedAt(iv gate.Intervention, now time.Time) time.Time {
	if iv.ExecutedAt != nil {
		return iv.ExecutedAt.UTC().Truncate(time.Microsecond)
	}
	return now
}

// settleDue evaluates every outcome whose deadline has come, once. It stops at once when ctx ends.
func (s *Service) settleDue(ctx context.Context, now time.Time) error {
	due, err := s.store.Due(ctx, now, MaxList)
	if err != nil {
		return err
	}
	var errs []error
	for _, o := range due {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		set, ok := s.guardEvaluate(ctx, o)
		if !ok {
			continue
		}
		if _, err := s.store.Settle(ctx, o.InterventionID, set); err != nil && !errors.Is(err, ErrSettled) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// guardEvaluate is evaluate with a panic in a kind logged and the outcome left pending.
func (s *Service) guardEvaluate(ctx context.Context, o Outcome) (set Settlement, ok bool) {
	defer recoverSweep("evaluate", o.InterventionID)
	return s.evaluate(ctx, o)
}

// evaluate decides how a due outcome ends, by the clock at the start and at the end of its own
// read: a read that starts or ends after the grace is never met or missed. The outcome is
// stamped with the time its read ended. ok is false when it stays pending to be retried, or
// when ctx ended during the read: nothing is settled or logged then.
func (s *Service) evaluate(ctx context.Context, o Outcome) (Settlement, bool) {
	if now := s.now(); now.After(o.Deadline.Add(s.Grace)) {
		return s.late(o, now), true
	}
	iv, err := s.gate.Get(ctx, o.InterventionID)
	if err != nil {
		return s.readFailed(ctx, o, s.now(), err)
	}
	w := s.watched(iv.Kind)
	if w == nil {
		return unknown(ReasonKindGone, s.now()), true
	}
	readCtx, cancel := context.WithTimeout(ctx, gate.ExecuteTimeout)
	defer cancel()
	seen, err := s.kinds[iv.Kind].Current(readCtx, gate.Proposal{
		Kind: iv.Kind, Subject: iv.Subject, Reason: iv.Reason, Evidence: iv.Evidence,
		Expect: iv.Expect, Args: iv.Args, ClientKey: iv.ClientKey,
	})
	now := s.now() // the end of the read
	switch {
	case ctx.Err() != nil:
		return Settlement{}, false
	case errors.Is(err, gate.ErrSubjectNotFound):
		return unknown(ReasonSubjectGone, now), true
	case err != nil:
		return s.readFailed(ctx, o, now, err)
	case now.After(o.Deadline.Add(s.Grace)):
		return s.late(o, now), true
	}
	status := StatusMissed
	if w.Reached(iv, seen) {
		status = StatusMet
	}
	return Settlement{Status: status, At: now}, true
}

// watched is the registered kind with that name when it still declares goals, or nil.
func (s *Service) watched(k gate.Kind) Watched {
	w, _ := s.kinds[k].(Watched)
	return w
}

// late is how an outcome ends that was read after its grace: read_failed when an earlier read
// had failed, checked_late otherwise.
func (s *Service) late(o Outcome, now time.Time) Settlement {
	if o.ReadFailures > 0 {
		return unknown(ReasonReadFailed, now)
	}
	return unknown(ReasonCheckedLate, now)
}

func unknown(r Reason, now time.Time) Settlement {
	return Settlement{Status: StatusUnknown, Reason: r, At: now}
}

// readFailed counts a failed read and leaves the outcome pending to be read again, until the
// read at the end of its grace fails too.
func (s *Service) readFailed(ctx context.Context, o Outcome, now time.Time, err error) (Settlement, bool) {
	if ctx.Err() != nil {
		return Settlement{}, false
	}
	slog.Warn("outcome sweep: reading the subject failed", "intervention", o.InterventionID, "err", err)
	if !now.Before(o.Deadline.Add(s.Grace)) {
		return unknown(ReasonReadFailed, now), true
	}
	if err := s.store.RecordReadFailure(ctx, o.InterventionID); err != nil && !errors.Is(err, ErrSettled) {
		slog.Warn("outcome sweep: recording the failed read failed", "intervention", o.InterventionID, "err", err)
	}
	return Settlement{}, false
}
