"""Variant of evaluation and monitoring, on a live model. Sources: Anthropic, "Building effective
agents" (evals on the real model); Gulli, "Agentic Design Patterns" (Evaluation and Monitoring).

Problem: a scripted case proves the plumbing, not that a live model chooses the right action. Some
cases are about the plumbing alone (bad JSON, a model error, a kind off the list); those say nothing
about a model and must not be run live.

Flow:

    1. select   a case runs live when it has exactly one scripted decision (equal answers count
                once; the extract's and a critic's answers are not decisions), that answer is
                well-formed, no redraft is scripted, and the case expects no fault; the rest
                are listed
    2. run      each selected case is built with its own fakes and run `repeats` times on the
                live model, one at a time, with the same worker a real run uses
    3. record   per run: pass or fail, the mismatches, what was decided, whether a proposal was
                sent, the cost and model ids the CLI reported, and wall time
    4. write    one JSON document (schema live.v2) per agent and arm: meta, the cases not run live, and
                every run

A with/without pair is arm-stable: the cases are chosen from the with-spec and run unchanged, each
with its own `expect`, in both arms; only the spec differs. The judge is `strict` (the same comparison
as the scripted run) or `decision` (outcome, proposal count, kind, args and report body); every run
records both, and the judge names the one the command's exit status and printout follow.

Switch: `python -m aag eval <agent dir> --live [--repeats N] [--json OUT] [--cases A,B]
[--without PATTERN] [--judge strict|decision]`.

Scenario: the widget agent has six cases; the proposal and wait cases run live, the four fault cases
are listed as not run live.

Cost: each run is one model call through the user's own CLI login, so a full set takes minutes.

Not for: a CI gate. A live model's answers vary; this reports a rate over runs, it does not fail on
one miss.

Eval: aag/tests/test_evals_live.py::test_a_live_run_records_cost_model_and_proposal.
"""

from __future__ import annotations

import time
from collections.abc import Callable, Collection
from dataclasses import dataclass, field
from typing import Any, Protocol

from pydantic import ValidationError

from aag.evals import runner
from aag.evals.case import Case
from aag.ports.model import Model, unwrap
from aag.ports.types import Spec
from aag.runtime.decision import Decision


@dataclass(frozen=True)
class Usage:
    """What the model CLI reported for the runs since the last look: its cost and model ids."""

    cost_usd: float | None
    models: list[str]


class UsageProbe(Protocol):
    def take(self) -> Usage: ...


@dataclass(frozen=True)
class Selection:
    live: list[Case]
    skipped: list[tuple[str, str]]  # (case name, why it is not run live)


def well_formed(entry: Any) -> bool:
    """A scripted answer that is a decision, not a raw string, a fault or an invalid mapping."""
    if not isinstance(entry, dict) or "fault" in entry:
        return False
    try:
        Decision.model_validate(entry)
    except ValidationError:
        return False
    return True


PATTERN_STEPS = ("evaluate", "optimize")  # scripted answers tagged for a pattern's own model step


def tagged(entry: Any) -> str | None:
    return entry.get("step") if isinstance(entry, dict) and "reply" in entry else None


def is_plan(entry: Any) -> bool:
    """A scripted answer of the investigate loop's plan step: an object with only `next`."""
    answer = unwrap(entry)
    return isinstance(answer, dict) and set(answer) == {"next"}


def decisions_scripted(case: Case, chained: bool) -> list[Any]:
    """The distinct decide answers a case scripts. The chain's extract answer (with `chained`) and the
    critic's verdicts and the plan answers are the pattern steps' own and not counted; equal answers are
    one, because a vote asks the live model for each of them anyway."""
    answers = case.model[1:] if chained else case.model
    own = [unwrap(a) for a in answers if tagged(a) not in PATTERN_STEPS and not is_plan(a)]
    return [a for i, a in enumerate(own) if a not in own[:i]]


def skip_reason(case: Case, chained: bool = False, orchestrated: bool = False) -> str | None:
    """Why a case says nothing about a live model, or None when it runs live. With `chained`, the
    case's first scripted answer is the chain's extract; the live model gives its own, so only what
    follows it is the decision. With `orchestrated`, the scripted answers are the plan, the workers' and
    the combine step's, none of them a decision: a case runs live when it expects no fault and says its
    prompt checks are for the scripted run only, so a live run is judged on the outcome and the report."""
    if case.expect.fault is not None:
        return f"it expects the fault {case.expect.fault!r}, which does not depend on the model"
    if orchestrated:
        if case.expect.prompts_scripted_only:
            return None
        return (
            "it scripts the plan, workers and combine step; only a case with scripted-only prompts runs live"
        )
    if any(tagged(a) == "optimize" for a in case.model):
        return "it scripts a redraft, which only follows from the draft it scripts"
    answers = decisions_scripted(case, chained)
    if len(answers) != 1:
        return "it scripts no model answer or several, so it tests the plumbing"
    if not well_formed(answers[0]):
        return "its scripted answer is not a well-formed decision"
    return None


def select(
    cases: list[Case],
    only: str | Collection[str] | None = None,
    *,
    chained: bool = False,
    orchestrated: bool = False,
) -> Selection:
    names = {only} if isinstance(only, str) else only
    chosen = [c for c in cases if names is None or c.name in names]
    live = [c for c in chosen if skip_reason(c, chained, orchestrated) is None]
    skipped = [(c.name, why) for c in chosen if (why := skip_reason(c, chained, orchestrated)) is not None]
    return Selection(live, skipped)


@dataclass(frozen=True)
class LiveRun:
    case: str
    repeat: int
    passed: bool
    mismatches: list[str]
    outcome: str
    kind: str | None
    args: dict[str, Any] | None
    sent_proposal: bool
    cost_usd: float | None
    models: list[str]
    wall_ms: int
    fault: str | None = None
    steps: list[str] | None = None
    model_calls: int = 0
    decision_passed: bool = True
    decision_mismatches: list[str] = field(default_factory=list)

    def passed_under(self, judge: str) -> bool:
        """Whether the run passes under the judge: `strict` (the whole comparison) or `decision`."""
        return self.decision_passed if judge == "decision" else self.passed

    def as_json(self) -> dict[str, Any]:
        return {
            "case": self.case, "repeat": self.repeat, "passed": self.passed,
            "mismatches": self.mismatches, "outcome": self.outcome, "kind": self.kind,
            "args": self.args, "sent_proposal": self.sent_proposal,
            "total_cost_usd": self.cost_usd, "models": self.models, "wall_ms": self.wall_ms,
            "fault": self.fault, "steps": self.steps, "model_calls": self.model_calls,
            "decision_passed": self.decision_passed, "decision_mismatches": self.decision_mismatches,
        }  # fmt: skip


JUDGES = ("strict", "decision")


async def run_case_once(
    spec: Spec,
    case: Case,
    model: Model,
    probe: UsageProbe,
    repeat: int,
    make_clock: runner.MakeClock,
) -> LiveRun:
    [rig] = runner.build([case], lambda _script: model, make_clock=make_clock, source="live")
    probe.take()  # whatever an earlier call left is not this run's
    started = time.monotonic()
    await runner.work(spec, [rig])
    wall_ms = round((time.monotonic() - started) * 1000)
    usage = probe.take()
    bad, decision = runner.mismatches(rig), runner.decision_mismatches(rig)
    sent = rig.gate.proposals[0] if rig.gate.proposals else None
    outcome = rig.result.outcome if rig.result else "crashed"
    return LiveRun(
        case=case.name, repeat=repeat, passed=not bad, mismatches=bad, outcome=outcome,
        kind=sent["kind"] if sent else None, args=sent["args"] if sent else None,
        sent_proposal=sent is not None, cost_usd=usage.cost_usd, models=usage.models, wall_ms=wall_ms,
        fault=rig.result.fault if rig.result else None, steps=[r["name"] for r in rig.sink.records],
        model_calls=len(rig.asked.requests), decision_passed=not decision, decision_mismatches=decision,
    )  # fmt: skip


async def run_live(
    spec: Spec,
    selection: Selection,
    model: Model,
    probe: UsageProbe,
    *,
    repeats: int,
    make_clock: runner.MakeClock,
    on_run: Callable[[LiveRun], None] = lambda _run: None,
) -> list[LiveRun]:
    """Every selected case, `repeats` times, one run at a time."""
    runs = []
    for case in selection.live:
        for repeat in range(repeats):
            run = await run_case_once(spec, case, model, probe, repeat, make_clock)
            on_run(run)
            runs.append(run)
    return runs


@dataclass(frozen=True)
class Provenance:
    """Where a result file came from: enough to tell two files of one pair apart, and to refuse a pair
    whose cases or models differ."""

    run_id: str = ""
    started_at: str = ""
    git_commit: str | None = None
    cli_version: str | None = None
    cases_sha256: str = ""
    spec_sha256: str = ""


def document(
    *, date: str, example: str, agent: str, setting: str, repeats: int, selection: Selection,
    runs: list[LiveRun], without: str | None = None, spec: str = "", judge: str = "strict",
    provenance: Provenance = Provenance(), variant: str | None = None,
) -> dict[str, Any]:  # fmt: skip
    models = sorted({m for r in runs for m in r.models})
    return {
        "meta": {
            "schema": "live.v2", "run_id": provenance.run_id, "started_at": provenance.started_at,
            "arm": "with" if without is None else "without", "judge": judge,
            "git_commit": provenance.git_commit, "cli_version": provenance.cli_version,
            "cases_sha256": provenance.cases_sha256, "spec_sha256": provenance.spec_sha256,
            "date": date, "example": example, "agent": agent, "setting": setting, "repeats": repeats,
            "without": without, "variant": variant, "spec": spec,
            "models": models, "cases_live": [c.name for c in selection.live],
            "not_run_live": [{"case": name, "why": why} for name, why in selection.skipped],
        },
        "runs": [r.as_json() for r in runs],
    }  # fmt: skip
