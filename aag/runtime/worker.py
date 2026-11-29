"""The worker: claim a task, gather, decide, check, act, finish; one trace.v1 record per step.

Flow of run():

    1. claim    the gate hands over the next task this agent owns
    2. gather   the spec's read tools run, each result wrapped as untrusted
    3. decide   the model is asked once; its answer is parsed and schema-checked
    4. check    guardrails: the kind is allowed, the text fits, the expectation is built
    5. act      propose, report, or nothing (wait, escalate)
    6. finish   the task is finished with how it ended

A fault in any step skips to recover, which escalates and finishes. poll() calls run() until told
to stop.
"""

from __future__ import annotations

import asyncio
import json
import logging
import os
from collections.abc import Callable, Iterator
from contextlib import contextmanager
from dataclasses import dataclass, field
from typing import Any

from aag.ports.clock import Clock
from aag.ports.gate import GateDenied, GatePort, GateUnavailable
from aag.ports.model import Model, ModelError, ModelRefused, ModelReply, ModelRequest
from aag.ports.tools import ToolPort
from aag.ports.trace import TraceSink
from aag.ports.types import Spec, Task
from aag.runtime import decision as decisions
from aag.runtime import guardrails, prompt, recover, tools
from aag.runtime import spec as spec_mod
from aag.runtime.decision import Decision
from aag.runtime.faults import (
    CANCELLED,
    FINISH_FAILED,
    GATE_DENIED,
    GATE_UNAVAILABLE,
    GUARDRAIL,
    INTERNAL,
    MODEL_ERROR,
    MODEL_REFUSED,
    AgentFault,
)
from aag.runtime.trace import Tracer

log = logging.getLogger("aag.worker")

IDLE_S = 5.0
CLAIM_BACKOFF_START_S = 1.0
CLAIM_BACKOFF_MAX_S = 30.0


@dataclass
class Deps:
    gate: GatePort
    tools: ToolPort
    model: Model
    clock: Clock
    sink: TraceSink
    source: str  # "scripted" or "live": recorded on every trace record
    rand: Callable[[int], bytes] = os.urandom


@dataclass(frozen=True)
class RunResult:
    task_id: str
    run_id: str
    outcome: str
    fault: str | None
    left_claimed: bool


@dataclass
class Ctx:
    deps: Deps
    spec: Spec
    task: Task
    tracer: Tracer


@dataclass
class Gathered:
    values: dict[str, Any] = field(default_factory=dict)
    texts: list[tuple[str, str]] = field(default_factory=list)  # (label, text for the prompt)


@dataclass
class StepOut:
    """What a step fills in while it runs; `traced` writes it into the record."""

    output: str = ""
    note: str = ""
    fault: str | None = None
    model: dict[str, Any] | None = None
    tool: dict[str, Any] | None = None


@contextmanager
def traced(ctx: Ctx, *, pattern: str, actor: str, name: str, mark: str, input: str) -> Iterator[StepOut]:
    """Emit one record for the block, including expected and unexpected faults."""
    out, started = StepOut(), ctx.deps.clock.now()

    with ctx.tracer.span() as span_id:

        def record() -> None:
            ctx.tracer.step(
                pattern=pattern, actor=actor, name=name, mark=mark, input=input, output=out.output,
                started_at=started, note=out.note, fault=out.fault, model=out.model, tool=out.tool,
                span_id=span_id,
            )  # fmt: skip

        try:
            yield out
        except AgentFault as fault:
            out.fault, out.note = fault.code, fault.note
            if not out.output:
                out.output = f"{fault.note} ({fault.detail})" if fault.detail else fault.note
            record()
            raise
        except Exception as exc:
            out.fault, out.note = INTERNAL, f"{type(exc).__name__}: {exc}"
            if not out.output:
                out.output = out.note
            record()
            raise
        except asyncio.CancelledError:
            out.fault, out.note = CANCELLED, "the step was cancelled"
            if not out.output:
                out.output = out.note
            record()
            raise
        record()


async def run(deps: Deps, spec: Spec) -> RunResult | None:
    """One task through the six steps. None when there was nothing to claim."""
    task = await deps.gate.claim()  # step 1; its record is written once there is a task to name
    if task is None:
        return None
    tracer = Tracer(
        deps.sink,
        deps.clock,
        task_id=task.id,
        agent=spec.name,
        spec=spec.ref,
        source=deps.source,
        rand=deps.rand,
    )
    return await work(Ctx(deps, spec, task, tracer))


async def work(ctx: Ctx) -> RunResult:
    fault: AgentFault | None = None
    try:
        record_claim(ctx)
        require_owned(ctx)
        gathered = await gather(ctx)
        decision = await decide(ctx, gathered)
        checked = check(ctx, decision, gathered)
        outcome, note = await act(ctx, decision, checked)
        done = await finish(ctx, outcome, note)
    except AgentFault as raised:
        fault = raised
        done = await escalate(ctx, raised)
    except Exception as exc:  # a bug must not leave the task claimed: escalate it like a fault
        fault = AgentFault(INTERNAL, INTERNAL_NOTE, f"{type(exc).__name__}: {exc}")
        done = await escalate(ctx, fault)
    return conclude(ctx, done, fault)


def record_claim(ctx: Ctx) -> None:
    t = ctx.task
    ctx.tracer.step(
        pattern="worker", actor="gate", name="claim", mark="[1 claim]", input=ctx.spec.ref,
        output=f"{t.kind} about {t.subject.kind} {t.subject.id}", started_at=ctx.deps.clock.now(),
    )  # fmt: skip


def require_owned(ctx: Ctx) -> None:
    if ctx.task.kind not in ctx.spec.owns:
        raise AgentFault(GUARDRAIL, f"guardrail: task kind {ctx.task.kind!r} is not one this agent owns")


async def gather(ctx: Ctx) -> Gathered:
    """Step 2: each read in the spec, one record each."""
    got = Gathered()
    for step in ctx.spec.gather:
        args: dict[str, Any] = {}
        with traced(
            ctx, pattern="tool_use", actor="tool", name=f"read {step.into}", mark="[2 gather]",
            input=f"{step.tool}({json.dumps(step.args, sort_keys=True)})",
        ) as out:  # fmt: skip
            out.tool = {"name": step.tool}
            try:
                args = spec_mod.resolve_args(step.args, ctx.task.model_dump())
            except KeyError as exc:
                ref = next(
                    value
                    for value in step.args.values()
                    if isinstance(value, str) and value.startswith(spec_mod.TASK_PREFIX)
                )
                raise AgentFault(
                    GUARDRAIL, f"gather {step.tool} needs {ref}, which the task does not have"
                ) from exc
            try:
                res = await tools.run(ctx.deps.tools, ctx.spec, step.tool, args, untrusted=step.untrusted)
            except AgentFault as fault:
                if not step.optional:
                    raise
                res = tools.wrap({"unavailable": fault.note}, untrusted=step.untrusted)
                out.fault, out.note = fault.code, "optional read failed; the run continues"
            out.output = res.text
        got.values[step.into] = res.value
        got.texts.append((step.label, res.text))
    return got


async def decide(ctx: Ctx, gathered: Gathered) -> Decision:
    """Step 3: one model call, then the answer parsed. One record, whatever happens."""
    request = ModelRequest(
        system=prompt.system(ctx.spec), prompt=prompt.build(ctx.spec, ctx.task, gathered.texts),
        schema=decisions.answer_schema(), tier=ctx.spec.model_tier, step="decide",
        timeout_s=ctx.spec.limits.model_timeout_s,
    )  # fmt: skip
    with traced(
        ctx, pattern="worker", actor="model", name="decide", mark="[3 decide]", input=request.prompt
    ) as out:
        reply = await ask(ctx, request)
        out.output = reply.text
        out.model = {
            "name": reply.model,
            "input_tokens": reply.input_tokens,
            "output_tokens": reply.output_tokens,
        }
        return decisions.parse(reply.text, ctx.spec)


async def ask(ctx: Ctx, request: ModelRequest) -> ModelReply:
    limit = ctx.spec.limits.model_timeout_s
    try:
        return await asyncio.wait_for(ctx.deps.model.complete(request), limit + 5.0)
    except TimeoutError as exc:
        raise AgentFault(MODEL_ERROR, f"the model did not answer in {limit:g} s") from exc
    except ModelRefused as exc:
        raise AgentFault(MODEL_REFUSED, "the model refused to answer", str(exc)) from exc
    except ModelError as exc:
        raise AgentFault(MODEL_ERROR, "the model call failed", str(exc)) from exc


def check(ctx: Ctx, decision: Decision, gathered: Gathered) -> guardrails.Checked:
    """Step 4: guardrails over the decision."""
    shown = decision.model_dump_json()
    step = {"pattern": "guardrails", "actor": "code", "name": "check", "mark": "[4 check]"}
    with traced(ctx, input=shown, **step) as out:
        checked = guardrails.run(ctx.spec, decision, gathered.values)
        out.output = (
            "allowed"
            if decision.action != "propose"
            else f"kind {decision.kind} allowed; expect {checked.expect}"
        )
    return checked


async def act(ctx: Ctx, decision: Decision, checked: guardrails.Checked) -> tuple[str, str]:
    """Step 5: what the decision does. Returns the outcome and the note to finish with."""
    with traced(
        ctx, pattern="worker", actor="gate", name="act", mark="[5 act]", input=decision.action
    ) as out:
        if decision.action == "propose":
            outcome, note, out.output = await propose(ctx, decision, checked)
        elif decision.action == "report":
            outcome, note, out.output = await submit(ctx, decision)
        else:
            outcome, note = (
                ("waited" if decision.action == "wait" else "escalated"),
                decisions.note_of(decision),
            )
            out.output = f"{decision.action}: nothing sent to the gate"
    return outcome, note


INTERNAL_NOTE = "internal error"
UNAVAILABLE_NOTE = "the gate could not be reached"


def denied_note(what: str) -> str:
    """The note for a gate denial. The gate's own text can quote what the model sent (an id, a
    kind), so the note says only that the gate said no; the reason is on the denied row in its ledger."""
    return f"the gate denied the {what}; its reason is in the ledger"


async def propose(ctx: Ctx, d: Decision, checked: guardrails.Checked) -> tuple[str, str, str]:
    task = ctx.task
    last: GateUnavailable | None = None
    for attempt in range(1, recover.ATTEMPTS + 1):
        try:
            # Same client key every try: a stored proposal with a lost answer is returned, not duplicated.
            iv = await ctx.deps.gate.propose(
                kind=d.kind, subject=task.subject, reason=d.reason, evidence=d.evidence,
                expect=checked.expect, args=d.args, client_key=f"{task.id}:{d.kind}",
            )  # fmt: skip
            return "proposed", d.reason, f"{d.kind} {iv.id} {iv.status}"
        except GateDenied as exc:
            raise AgentFault(GATE_DENIED, denied_note(f"{d.kind} proposal")) from exc
        except GateUnavailable as exc:
            last = exc
            if attempt < recover.ATTEMPTS:
                await ctx.deps.clock.sleep(recover.BACKOFF_S * attempt)
    raise AgentFault(GATE_UNAVAILABLE, UNAVAILABLE_NOTE, str(last))


async def submit(ctx: Ctx, d: Decision) -> tuple[str, str, str]:
    try:
        rep = await ctx.deps.gate.submit_report(
            task_id=ctx.task.id, title=d.title, body=d.body, evidence=d.evidence
        )
    except GateDenied as exc:
        raise AgentFault(GATE_DENIED, denied_note("report")) from exc
    except GateUnavailable as exc:
        raise AgentFault(GATE_UNAVAILABLE, UNAVAILABLE_NOTE, str(exc)) from exc
    return "reported", d.title, f"report {rep.id}"


async def finish(ctx: Ctx, outcome: str, note: str) -> recover.Finished:
    """Step 6: finish the task, retried."""
    with traced(
        ctx, pattern="worker", actor="gate", name="finish", mark="[6 finish]", input=f"{outcome}: {note}"
    ) as out:  # fmt: skip
        done = await recover.finish(ctx.deps.gate, ctx.deps.clock, ctx.task.id, outcome, note)
        note_finish(out, done)
    return done


async def escalate(ctx: Ctx, fault: AgentFault) -> recover.Finished:
    """The fault path of step 6: recover escalates and finishes."""
    with traced(
        ctx, pattern="exception_handling", actor="gate", name="finish", mark="[6 finish]",
        input=f"{fault.code}: {fault.note}" + (f" ({fault.detail})" if fault.detail else ""),
    ) as out:  # fmt: skip
        done = await recover.run(ctx.deps.gate, ctx.deps.clock, ctx.task.id, fault)
        note_finish(out, done)
    return done


def note_finish(out: StepOut, done: recover.Finished) -> None:
    if done.done:
        out.output = f"{done.outcome}: {done.note}"
        out.note = f"finished after {done.attempts} attempt(s)"
    else:
        out.fault = FINISH_FAILED
        out.output = f"finish failed {done.attempts} times: {done.error}"


def conclude(ctx: Ctx, done: recover.Finished, fault: AgentFault | None) -> RunResult:
    """The outcome record, the last of the run."""
    code = FINISH_FAILED if not done.done else (fault.code if fault else None)
    ctx.tracer.outcome(done.outcome, code, left_claimed=not done.done, note=done.note)
    return RunResult(ctx.task.id, ctx.tracer.run_id, done.outcome, code, not done.done)


async def poll(
    deps: Deps, spec: Spec, *, once: bool, stop: Callable[[], bool], idle_s: float = IDLE_S
) -> int:
    """Run tasks until stopped or, with `once`, one claim attempt. Returns the exit code: 1 when a
    task was left claimed or a one-shot claim failed. Stop is checked between tasks."""
    backoff = CLAIM_BACKOFF_START_S
    while not stop():
        try:
            result = await run(deps, spec)
        except (GateUnavailable, GateDenied) as exc:
            log.warning("claim failed: %s", exc)
            if once:
                return 1
            await deps.clock.sleep(backoff)
            backoff = min(backoff * 2, CLAIM_BACKOFF_MAX_S)
            continue
        backoff = CLAIM_BACKOFF_START_S
        if result is not None and result.left_claimed:
            log.error("task %s left claimed: finish failed", result.task_id)
            return 1
        if once:
            return 0
        if result is None:
            await deps.clock.sleep(idle_s)
    return 0
