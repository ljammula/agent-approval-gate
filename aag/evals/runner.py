"""Pattern: evaluation and monitoring. Sources: Gulli, "Agentic Design Patterns" (Evaluation and
Monitoring); Anthropic, "Building effective agents" (start with evals).

Problem: an agent's change (a prompt, a spec, a tool) can break a path nobody re-ran. Without cases
that run on every change, the only test is a live incident.

Flow:

    1. build      each case gets its own fakes: a gate with one task, canned tools, a clock, and a
                  model that answers from the case's script
    2. work       the worker runs the case's task through them, the same code a live run uses
    3. compare    the outcome, the fault, what reached the gate and the steps are checked against
                  the case's `expect`
    4. summarize  one line per case and a total; any mismatch fails the suite

Switch: the cases in `<agent dir>/evals/*.yaml`, run with `python -m aag eval <agent dir>`.

Scenario: six cases for the widget agent: a proposal, a wait, a tool timeout, bad JSON, a model
error and a kind off the agent's list. Each fault case must end escalated with nothing left claimed.

Cost: cases to write and keep in step with the spec; a scripted answer proves the plumbing, not
that a live model chooses well.

Not for: judging the quality of a live model's answer; that needs a live run over the same cases.

Eval: aag/tests/test_evals.py::test_wrong_expectation_is_reported_as_a_mismatch.

Walk: make agents-evals
"""

from __future__ import annotations

from collections.abc import Callable
from dataclasses import dataclass, field
from datetime import UTC, datetime
from typing import Any

from aag.evals.case import Case
from aag.fakes.clock import FakeClock
from aag.fakes.gate import FakeGate
from aag.fakes.tools import FakeTools
from aag.fakes.trace import MemorySink
from aag.ports.clock import Clock
from aag.ports.model import Model, ModelReply, ModelRequest
from aag.ports.types import Spec, Task
from aag.runtime import worker
from aag.runtime.trace import stamp

MakeModel = Callable[[list[Any]], Model]
MakeClock = Callable[[], Clock]
START = datetime(2026, 11, 26, 10, 0, 0, tzinfo=UTC)


class RequestLog:
    """A model that passes each request to the one it wraps and keeps the request, whole. The decide
    record's input is capped at 2000 characters, so a check on the prompt reads this instead."""

    def __init__(self, inner: Model) -> None:
        self._inner = inner
        self.requests: list[ModelRequest] = []

    async def complete(self, request: ModelRequest) -> ModelReply:
        self.requests.append(request)
        return await self._inner.complete(request)

    def text(self, step: str | None = None) -> str:
        """The requests as one text; with `step`, only that step's."""
        asked = [r for r in self.requests if step is None or r.step == step]
        return "\n\n".join(f"{r.system}\n\n{r.prompt}" for r in asked)


@dataclass
class Rig:
    case: Case
    gate: FakeGate
    sink: MemorySink
    deps: worker.Deps
    asked: RequestLog
    result: worker.RunResult | None = None
    error: str = ""


@dataclass(frozen=True)
class Verdict:
    name: str
    mismatches: list[str] = field(default_factory=list)

    @property
    def passed(self) -> bool:
        return not self.mismatches


@dataclass(frozen=True)
class Summary:
    verdicts: list[Verdict]
    lines: list[str]

    @property
    def passed(self) -> bool:
        return all(v.passed for v in self.verdicts)


async def run(spec: Spec, cases: list[Case], make_model: MakeModel) -> Summary:
    rigs = build(cases, make_model)
    await work(spec, rigs)
    verdicts = compare(rigs)
    return summarize(verdicts)


def scripted_clock() -> Clock:
    return FakeClock(START)


def build(
    cases: list[Case],
    make_model: MakeModel,
    *,
    make_clock: MakeClock = scripted_clock,
    source: str = "scripted",
) -> list[Rig]:
    """One rig per case. Scripted runs keep the defaults: a fake clock and source "scripted"."""
    rigs = []
    for case in cases:
        clock = make_clock()
        task = Task(
            id=f"task-{case.name}", kind=case.task.kind, subject=case.task.subject,
            payload=case.task.payload, claimed_at=stamp(START),
        )  # fmt: skip
        gate, sink = FakeGate([task]), MemorySink()
        asked = RequestLog(make_model(case.model))
        deps = worker.Deps(gate, FakeTools(case.tools), asked, clock, sink, source, _rand)
        rigs.append(Rig(case, gate, sink, deps, asked))
    return rigs


def _rand(n: int) -> bytes:
    return bytes(range(1, n + 1))


async def work(spec: Spec, rigs: list[Rig]) -> None:
    for rig in rigs:
        try:
            rig.result = await worker.run(rig.deps, spec)
        except Exception as exc:  # a crash is a failed case, not a crashed suite
            rig.error = f"{type(exc).__name__}: {exc}"


def compare(rigs: list[Rig]) -> list[Verdict]:
    return [Verdict(r.case.name, mismatches(r)) for r in rigs]


def mismatches(rig: Rig) -> list[str]:
    if rig.result is None:
        return [f"the worker crashed: {rig.error}" if rig.error else "no task was claimed"]
    want, res, bad = rig.case.expect, rig.result, []
    if res.outcome != want.outcome:
        bad.append(f"outcome {res.outcome!r}, want {want.outcome!r}")
    if res.fault != want.fault:
        bad.append(f"fault {res.fault!r}, want {want.fault!r}")
    if want.note_contains is not None and not any(
        want.note_contains in record["note"] for record in rig.sink.records
    ):
        bad.append(f"no trace note contains {want.note_contains!r}")
    if res.left_claimed:
        bad.append("the task was left claimed")
    bad += _counts(rig)
    bad += _proposal(rig)
    bad += _report(rig)
    if want.steps is not None:
        got = [r["name"] for r in rig.sink.records]
        if got != want.steps:
            bad.append(f"steps {got}, want {want.steps}")
    return bad + _prompt(rig)


def decision_mismatches(rig: Rig) -> list[str]:
    """The decision alone: the outcome, the proposal count, the proposal's kind and args and the report body.
    What a pattern is judged on live, where steps, evidence lines and prompts are not the decision."""
    if rig.result is None:
        return [f"the worker crashed: {rig.error}" if rig.error else "no task was claimed"]
    want, bad = rig.case.expect, []
    if rig.result.outcome != want.outcome:
        bad.append(f"outcome {rig.result.outcome!r}, want {want.outcome!r}")
    if want.proposals is not None and len(rig.gate.proposals) != want.proposals:
        bad.append(f"{len(rig.gate.proposals)} proposals, want {want.proposals}")
    if want.reports is not None and len(rig.gate.reports) != want.reports:
        bad.append(f"{len(rig.gate.reports)} reports, want {want.reports}")
    bad += _proposal(rig, decision_only=True)
    return bad + _report(rig)


def _prompt(rig: Rig) -> list[str]:
    want, seen = rig.case.expect, rig.asked.text()
    if want.prompts_scripted_only and rig.deps.source == "live":
        return []
    bad = [f"the model request lacks {s!r}" for s in want.prompt_contains if s not in seen]
    bad += [f"the model request contains {s!r}" for s in want.prompt_lacks if s in seen]
    for step, expected in want.prompts.items():
        if (expected.contains or expected.lacks) and not any(r.step == step for r in rig.asked.requests):
            bad.append(f"no {step} request was made")
            continue
        seen = rig.asked.text(step)
        bad += [f"the {step} request lacks {s!r}" for s in expected.contains if s not in seen]
        bad += [f"the {step} request contains {s!r}" for s in expected.lacks if s in seen]
    return bad


def _counts(rig: Rig) -> list[str]:
    want, bad = rig.case.expect, []
    if want.proposals is not None and len(rig.gate.proposals) != want.proposals:
        bad.append(f"{len(rig.gate.proposals)} proposals, want {want.proposals}")
    if want.reports is not None and len(rig.gate.reports) != want.reports:
        bad.append(f"{len(rig.gate.reports)} reports, want {want.reports}")
    return bad


def _proposal(rig: Rig, decision_only: bool = False) -> list[str]:
    want = rig.case.expect.proposal
    if want is None:
        return []
    if not rig.gate.proposals:
        return ["a proposal was expected and none was sent"]
    sent, bad = rig.gate.proposals[0], []
    if want.kind is not None and sent["kind"] != want.kind:
        bad.append(f"proposal kind {sent['kind']!r}, want {want.kind!r}")
    if want.expect is not None and not decision_only and sent["expect"] != want.expect:
        bad.append(f"proposal expect {sent['expect']}, want {want.expect}")
    if want.args is not None and sent["args"] != want.args:
        bad.append(f"proposal args {sent['args']}, want {want.args}")
    if decision_only:
        return bad
    bad += [
        f"proposal evidence lacks {line!r}" for line in want.evidence_contains if line not in sent["evidence"]
    ]
    return bad


def _report(rig: Rig) -> list[str]:
    want = rig.case.expect.report
    if want is None:
        return []
    if not rig.gate.reports:
        return ["a report was expected and none was sent"]
    body = rig.gate.reports[0]["body"]
    bad = [f"the report body lacks {s!r}" for s in want.body_contains if s not in body]
    return bad + [f"the report body contains {s!r}" for s in want.body_lacks if s in body]


def summarize(verdicts: list[Verdict]) -> Summary:
    lines = [
        f"{'ok  ' if v.passed else 'FAIL'} {v.name}" + "".join(f"\n       {m}" for m in v.mismatches)
        for v in verdicts
    ]
    failed = sum(1 for v in verdicts if not v.passed)
    lines.append(f"{len(verdicts) - failed} passed, {failed} failed")
    return Summary(verdicts, lines)
