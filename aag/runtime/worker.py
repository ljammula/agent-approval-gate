"""The worker: claim a task, gather, decide, check, act, finish; one trace.v1 record per step.

Flow of run():

    1. claim    the gate hands over the next task this agent owns
    2. gather   the spec's read tools run, each result wrapped as untrusted
                (with `memory: ledger` the subject's earlier proposals are added after the reads;
                with `chain:` the free text is read, a typed claim is extracted and checked, and only
                the claim and the check are added; with `retrieve:` coded terms search a text corpus
                and the sections found are added; with `investigate:` the model then names reads
                for a task of a listed kind and they are made, up to a cap; with `figures:` code
                counts what was gathered into fact tables, and only those reach the prompt)
    3. decide   the model is asked once; its answer is parsed and schema-checked
                (with `vote:` and a task at the threshold it is asked n times at once and the
                ballots are compared; with `orchestrate:` a plan, up to three workers and a
                combine step take its place, and code writes the report)
    4. check    guardrails: the kind is allowed, the text fits, the expectation is built, the
                citations are retrieved ones
                (with `reflect:` a critic then checks the draft against the facts; one that is
                not grounded is redrafted once and checked again)
    5. act      propose, report, or nothing (wait, escalate)
    6. finish   the task is finished with how it ended

A fault in any step skips to recover, which escalates and finishes. poll() calls run() until told
to stop.
"""

from __future__ import annotations

import logging
from collections.abc import Callable
from dataclasses import dataclass

from aag.ports.gate import GateDenied, GateUnavailable
from aag.ports.model import ModelRequest
from aag.ports.types import Spec
from aag.runtime import (
    budget,
    figures,
    guardrails,
    investigate,
    memory,
    orchestrate,
    prompt,
    prompt_chain,
    recover,
    reflect,
    retrieve,
    vote,
)
from aag.runtime import decision as decisions
from aag.runtime import gather as gather_mod
from aag.runtime.decision import Decision
from aag.runtime.faults import (
    FINISH_FAILED,
    GATE_DENIED,
    GATE_UNAVAILABLE,
    GUARDRAIL,
    INTERNAL,
    AgentFault,
)
from aag.runtime.step import Ctx, Deps, Gathered, StepOut, ask, traced
from aag.runtime.trace import Tracer

__all__ = ["Ctx", "Deps", "Gathered", "StepOut", "ask", "traced"]

log = logging.getLogger("aag.worker")

IDLE_S = 5.0
CLAIM_BACKOFF_START_S = 1.0
CLAIM_BACKOFF_MAX_S = 30.0


@dataclass(frozen=True)
class RunResult:
    task_id: str
    run_id: str
    outcome: str
    fault: str | None
    left_claimed: bool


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
        if ctx.spec.budget is not None and ctx.spec.budget.task_seconds is not None:
            ctx.started_at = ctx.deps.clock.now()
        record_claim(ctx)
        require_owned(ctx)
        gathered = await gather(ctx)
        if ctx.spec.memory == "ledger":
            await memory.run(ctx, gathered)
        if ctx.spec.chain is not None:
            await prompt_chain.run(ctx, gathered)
        if retrieve.applies(ctx):
            await retrieve.run(ctx, gathered)
        if investigate.applies(ctx):
            await investigate.run(ctx, gathered)
        if ctx.spec.figures is not None:
            count(ctx, gathered)
        decision = await decided(ctx, gathered)
        checked = check(ctx, decision, gathered)
        decision, checked = await reflected(ctx, gathered, decision, checked)
        decision = filled(ctx, decision, gathered)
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
    """Step 2: each read in the spec, one record each; with `gather_mode: parallel` the reads overlap."""
    if ctx.spec.gather_mode == "parallel":
        return await gather_mod.run(ctx)
    got = Gathered()
    for step in ctx.spec.gather:
        read = await gather_mod.read(ctx, step)
        gather_mod.record(ctx, read)
        gather_mod.collect(got, read)
    return got


async def decided(ctx: Ctx, gathered: Gathered) -> Decision:
    """Step 3: the orchestration when the spec has it; else, for a spec with figures, a source cut at its
    cap is escalated with no model call; else one decide call."""
    if orchestrate.applies(ctx):
        return await orchestrate.run(ctx, gathered)
    return figures.stop(gathered.tables) or await decide(ctx, gathered)


def count(ctx: Ctx, gathered: Gathered) -> None:
    """With `figures:`, code counts the reads into fact tables. The raw reads leave the prompt: only the
    tables, whose group values are coded tokens, are shown to the model."""
    figs = ctx.spec.figures
    if figs is None:
        return
    with traced(
        ctx, pattern="worker", actor="code", name="count", mark="", input=", ".join(figs.slices)
    ) as out:  # fmt: skip
        gathered.tables = figures.build(figs, gathered.values)
        gathered.texts[:] = [("Fact tables", gathered.tables.render())]
        out.output = "; ".join(f"{t.name}: {len(t.facts)} fact(s)" for t in gathered.tables.tables)


def filled(ctx: Ctx, decision: Decision, gathered: Gathered) -> Decision:
    """A report the model wrote itself (no orchestration) has its placeholders filled once it has passed
    the checks; the orchestrated report is code's own and needs nothing."""
    if gathered.tables is None or orchestrate.applies(ctx) or decision.action != "report":
        return decision
    report = figures.fill_report(decision, gathered.tables)
    guardrails.check_bounds(report)  # the filled report, tables and all, still fits the gate's limits
    return report


async def decide(ctx: Ctx, gathered: Gathered) -> Decision:
    """Step 3: one model call, then the answer parsed. One record, whatever happens."""
    request = ModelRequest(
        system=prompt.system(ctx.spec), prompt=prompt.build(ctx.spec, ctx.task, gathered.texts),
        schema=decisions.answer_schema(), tier=budget.run(ctx, "decide"), step="decide",
        timeout_s=ctx.spec.limits.model_timeout_s,
    )  # fmt: skip
    if vote.applies(ctx.spec, gathered.values):
        return await vote.run(ctx, request)  # n calls at once; its own records stand for this step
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


async def reflected(
    ctx: Ctx, gathered: Gathered, decision: Decision, checked: guardrails.Checked
) -> tuple[Decision, guardrails.Checked]:
    """With `reflect:`, a draft that passed the guardrails is checked against the facts; a redraft
    goes through the guardrails again."""
    if ctx.spec.reflect is None:
        return decision, checked
    revised = await reflect.run(ctx, gathered, decision)
    if revised is decision:
        return decision, checked
    return revised, check(ctx, revised, gathered)


def check(ctx: Ctx, decision: Decision, gathered: Gathered) -> guardrails.Checked:
    """Step 4: guardrails over the decision."""
    shown = decision.model_dump_json()
    step = {"pattern": "guardrails", "actor": "code", "name": "check", "mark": "[4 check]"}
    with traced(ctx, input=shown, **step) as out:
        # Code's own report, built by the orchestration, is not prose to check; the model's is.
        trusted = [*gathered.retrieved.values(), *gathered.fault_notes]
        checked = guardrails.run(ctx.spec, decision, gathered.values, trusted)
        if not orchestrate.applies(ctx):
            guardrails.check_figures(decision, gathered.tables)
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
UNAVAILABLE_NOTE = "the gate could not be reached or failed"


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
            return "proposed", f"proposed {d.kind}", f"{d.kind} {iv.id} {iv.status}"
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
    return "reported", "reported", f"report {rep.id}"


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
