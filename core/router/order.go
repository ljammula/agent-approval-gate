package router

// Pattern: prioritization. Sources: Gulli, "Agentic Design Patterns" (Prioritization); the
// aging rule is the standard fix for starvation in priority queues.
//
// Problem: an agent with a backlog must take the most urgent work first, yet a low-priority
// alert must not wait forever behind a steady stream of urgent ones, and one kind with many
// alerts must not crowd out the others.
//
// Flow:
//
//	1. scheduledPeriods   one task per scheduled kind the agent owns, for the period that ended
//	2. rankedAlerts       open alerts of the agent's kinds, each with an effective priority:
//	                      min(MaxPriority, clamped priority + floor(age / AgeStep))
//	3. takeLevelsInTurn   levels from the highest down; inside one level the kinds take turns,
//	                      each kind keeping the source's sequence
//	4. (router.Claim)     each candidate goes to TaskStore.ClaimTask until one is recorded
//
// Switch: none: always on (the router ranks every claim). A source that gives every alert
// priority 0 gets plain age ranking within the kinds' turns.
//
// Scenario: kind "stuck" has a backlog of fresh priority-9 alerts and kind "late" has one
// priority-0 alert opened 90 minutes ago. After MaxPriority x AgeStep (90 minutes) the old alert
// is at level 9 beside the fresh ones, and the kinds take turns, so it is claimed within two
// claims instead of last.
//
// Cost: one pass and one stable sort over the open alerts per claim; no model calls.
//
// Not for: ranking by anything but priority and age (a model's urgency guess belongs in the
// alert source), or work no agent owns, which stays with people.
//
// Eval: TestPriorityClaimsHigherFirst, TestAgingLiftsAnOldLowPriorityAlert,
// TestKindsTakeTurnsWithinOneLevel (a backlog of one kind does not starve another),
// TestPriorityIsClamped.
//
// Walk: go test ./core/router -run 'Priority|Aging|Turns' -v

import (
	"bytes"
	"encoding/json"
	"slices"
	"time"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// Candidate is a task the router may claim and how far back a task for the same kind and subject
// counts as a duplicate. The task has no ID yet.
type Candidate struct {
	Task         Task
	DedupeWindow time.Duration
}

// Candidates lists what the agent may claim at now, best first: its scheduled periods, then its
// open alerts. It does no I/O.
func Candidates(agent string, reg Registry, open []AlertRef, now time.Time) []Candidate {
	return append(ScheduledCandidates(agent, reg, now), AlertCandidates(agent, reg, open, now)...)
}

// ScheduledCandidates is step 1 alone: it needs no alert source.
func ScheduledCandidates(agent string, reg Registry, now time.Time) []Candidate {
	return scheduledPeriods(agent, reg.Owners[agent], reg.Scheduled, now)
}

// AlertCandidates is steps 2 and 3: the agent's open alerts, ranked.
func AlertCandidates(agent string, reg Registry, open []AlertRef, now time.Time) []Candidate {
	return takeLevelsInTurn(agent, rankedAlerts(open, reg.Owners[agent], now), now)
}

// ranked is an open alert with the priority it competes at.
type ranked struct {
	alert     AlertRef
	priority  int // clamped, without aging
	effective int
}

// scheduledPeriods is one candidate for each scheduled kind in kinds, for the period that ended
// at the last multiple of its length before now. The subject is the period's start.
func scheduledPeriods(agent string, kinds []string, scheduled map[string]time.Duration, now time.Time) []Candidate {
	var out []Candidate
	for _, kind := range kinds {
		period, ok := scheduled[kind]
		if !ok {
			continue
		}
		end := now.Truncate(period)
		start := end.Add(-period)
		payload, _ := json.Marshal(map[string]string{
			"kind": kind, "period_start": start.Format(time.RFC3339), "period_end": end.Format(time.RFC3339),
		})
		out = append(out, Candidate{DedupeWindow: period, Task: Task{
			Agent: agent, Kind: kind, Payload: payload, ClaimedAt: now,
			Subject: gate.Subject{Kind: PeriodSubjectKind, ID: start.Format(time.RFC3339)},
		}})
	}
	return out
}

// rankedAlerts keeps the open alerts of kinds that can be stored as tasks and gives each its
// effective priority. They come back highest first; equal priorities keep the source's sequence.
func rankedAlerts(open []AlertRef, kinds []string, now time.Time) []ranked {
	var out []ranked
	for _, a := range open {
		if !slices.Contains(kinds, a.Kind) || !storableSubject(a) {
			continue
		}
		p := clampPriority(a.Priority)
		out = append(out, ranked{alert: a, priority: p, effective: min(MaxPriority, p+int(age(a, now)/AgeStep))})
	}
	slices.SortStableFunc(out, func(a, b ranked) int { return b.effective - a.effective })
	return out
}

func clampPriority(p int) int { return max(0, min(MaxPriority, p)) }

func age(a AlertRef, now time.Time) time.Duration { return max(0, now.Sub(a.OpenedAt)) }

// storableSubject: an alert whose kind or subject the tasks table cannot hold or index would fail
// every claim behind it, so it is not offered. The bounds are the gate's own.
func storableSubject(a AlertRef) bool {
	return gate.ValidKind(a.Kind) && gate.ValidSubjectKind(a.Subject.Kind) && gate.ValidSubjectID(a.Subject.ID)
}

// takeLevelsInTurn walks the levels from the highest down and, inside one level, takes the kinds
// in turn, so a backlog of one kind cannot starve another of the same level.
func takeLevelsInTurn(agent string, in []ranked, now time.Time) []Candidate {
	var out []Candidate
	for len(in) > 0 {
		n := 1
		for n < len(in) && in[n].effective == in[0].effective {
			n++
		}
		for _, r := range byKindInTurn(in[:n]) {
			out = append(out, Candidate{DedupeWindow: DedupeWindow, Task: Task{
				Agent: agent, Kind: r.alert.Kind, Subject: r.alert.Subject, Payload: safePayload(r.alert.Payload),
				Priority: r.priority, ClaimedAt: now,
			}})
		}
		in = in[n:]
	}
	return out
}

// byKindInTurn takes the alerts one kind at a time in turn. Each kind keeps its own sequence;
// the kinds take turns in the sequence they first appear.
func byKindInTurn(in []ranked) []ranked {
	var sequence []string
	queues := map[string][]ranked{}
	for _, r := range in {
		if _, seen := queues[r.alert.Kind]; !seen {
			sequence = append(sequence, r.alert.Kind)
		}
		queues[r.alert.Kind] = append(queues[r.alert.Kind], r)
	}
	var out []ranked
	for i := 0; len(sequence) > 0; i++ {
		remaining := sequence[:0]
		for _, k := range sequence {
			out = append(out, queues[k][i])
			if i+1 < len(queues[k]) {
				remaining = append(remaining, k)
			}
		}
		sequence = remaining
	}
	return out
}

// safePayload is raw rewritten as valid JSON that a jsonb column holds, and JSON null when it
// cannot be: it is not JSON, it holds \u0000, or it is over MaxPayloadBytes. Decoding and encoding
// again turns lone surrogates and invalid UTF-8 into U+FFFD, so one bad payload cannot block the
// claims behind it.
func safePayload(raw json.RawMessage) json.RawMessage {
	null := json.RawMessage("null")
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return null
	}
	out, err := json.Marshal(v)
	if err != nil || len(out) > MaxPayloadBytes || bytes.Contains(out, []byte(`\u0000`)) {
		return null
	}
	return out
}
