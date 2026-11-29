"""Pattern: parallelization (sectioning). Sources: Gulli, "Agentic Design Patterns" (Parallelization);
Anthropic, "Building effective agents" (parallelization: sectioning).

Problem: a task needs several reads that do not depend on each other, and a sequential agent waits
for each one before it starts the next, so the wait is the sum of the reads.

Flow:

    1. fan out  every read in the spec starts at once, each with its own time limit
    2. join     the results are taken in the spec's sequence; the first mandatory fault, in that
                sequence, is the one raised, exactly the fault a sequential gather would raise

Switch: `gather_mode: parallel` in the agent spec; the default is `sequential`.

Scenario: a stuck widget task needs three independent reads: the widget, its recent events and its
neighbours. Together they take as long as the slowest, and the evidence is the same.

Cost: more simultaneous calls on the tools; a read that a sequential run would never have made (it
stopped at an earlier fault) is made anyway, and its result is dropped.

Not for: a read whose arguments depend on an earlier read's result.

Eval: aag/tests/test_gather.py::test_parallel_result_equals_sequential,
test_first_mandatory_fault_in_spec_sequence_is_raised, test_four_50ms_reads_finish_under_120ms.

Walk: make walk P=parallelization
"""

from __future__ import annotations

import asyncio
import json
from dataclasses import dataclass
from datetime import datetime
from typing import Any

from aag.ports.types import GatherStep
from aag.runtime import spec as spec_mod
from aag.runtime import tools
from aag.runtime.faults import CANCELLED, GUARDRAIL, INTERNAL, AgentFault
from aag.runtime.step import Ctx, Gathered, traced

PATTERN = "parallelization"
OPTIONAL_NOTE = "optional read failed; the run continues"


@dataclass
class Read:
    """One read, finished: what it returned, or the fault that stops the run, and when it ran."""

    step: GatherStep
    input: str
    span_id: str
    started_at: datetime
    ended_at: datetime
    result: tools.ToolResult | None = None
    soft: AgentFault | None = None  # an optional read failed; the run goes on without it
    error: Exception | None = None  # a mandatory fault, or a bug, that stops the run


async def run(ctx: Ctx) -> Gathered:
    reads = await fan_out(ctx)
    return join(ctx, reads)


async def fan_out(ctx: Ctx) -> list[Read]:
    """Step 1: start every read at once and wait for all of them. A fault never cancels a sibling."""
    steps = ctx.spec.gather
    with traced(
        ctx, pattern=PATTERN, actor="code", name="fan out", mark="[1 fan out]",
        input=", ".join(step.into for step in steps),
    ) as out:  # fmt: skip
        reads = list(await asyncio.gather(*(read(ctx, step) for step in steps)))
        out.output = f"{len(reads)} reads started together"
    return reads


def join(ctx: Ctx, reads: list[Read]) -> Gathered:
    """Step 2: the records and results in the spec's sequence, then the first mandatory fault."""
    for item in reads:
        record(ctx, item)
    got = Gathered()
    stopped = next((item for item in reads if item.error is not None), None)
    with traced(
        ctx, pattern=PATTERN, actor="code", name="join", mark="[2 join]",
        input=f"{len(reads)} results",
    ) as out:  # fmt: skip
        for item in reads:
            if item.error is None:
                collect(got, item)
        if stopped is None or stopped.error is None:
            out.output = "evidence: " + ", ".join(item.step.into for item in reads)
        else:
            fields = fault_fields(stopped.error)
            out.fault = fields["fault"]
            out.output = f"read {stopped.step.into} failed ({fields['fault']}); the run stops"
            out.note = "the first mandatory fault in the spec's sequence; the run stops"
    if stopped is not None and stopped.error is not None:
        raise stopped.error
    return got


async def read(ctx: Ctx, step: GatherStep) -> Read:
    """One read. A fault is kept in the result, not raised, so a sibling read is never cut short."""
    started = ctx.deps.clock.now()
    with ctx.tracer.span() as span_id:
        item = Read(
            step, f"{step.tool}({json.dumps(step.args, sort_keys=True)})", span_id, started, started
        )  # fmt: skip
        try:
            await attempt(ctx, item)
        except Exception as exc:  # an AgentFault, or a bug: either stops the run at its turn
            item.error = exc
        except asyncio.CancelledError:  # no join will run, so the read writes its own record
            item.ended_at = ctx.deps.clock.now()
            item.error = AgentFault(CANCELLED, "the step was cancelled")
            record(ctx, item)
            raise
        item.ended_at = ctx.deps.clock.now()
    return item


def bound_args(ctx: Ctx, tool: str, args: dict[str, Any]) -> dict[str, Any]:
    """The spec's arguments with each `task.<path>` filled in, or a guardrail fault when the task lacks it."""
    try:
        return spec_mod.resolve_args(args, ctx.task.model_dump())
    except KeyError as exc:
        ref = next(
            value
            for value in args.values()
            if isinstance(value, str) and value.startswith(spec_mod.TASK_PREFIX)
        )
        raise AgentFault(GUARDRAIL, f"gather {tool} needs {ref}, which the task does not have") from exc


async def attempt(ctx: Ctx, item: Read) -> None:
    step = item.step
    args = bound_args(ctx, step.tool, step.args)
    try:
        item.result = await tools.run(ctx.deps.tools, ctx.spec, step.tool, args, untrusted=step.untrusted)
    except AgentFault as fault:
        if not step.optional:
            raise
        item.result = tools.wrap({"unavailable": fault.note}, untrusted=step.untrusted)
        item.soft = fault


def record(ctx: Ctx, item: Read) -> None:
    """The read's trace record, with the times the read itself had."""
    fields: dict[str, Any] = {"output": item.result.text if item.result else "", "note": "", "fault": None}
    if item.soft is not None:
        fields.update(fault=item.soft.code, note=OPTIONAL_NOTE)
    if item.error is not None:
        fields.update(fault_fields(item.error))
    ctx.tracer.step(
        pattern="tool_use", actor="tool", name=f"read {item.step.into}", mark="[2 gather]",
        input=item.input, started_at=item.started_at, ended_at=item.ended_at,
        tool={"name": item.step.tool}, span_id=item.span_id, **fields,
    )  # fmt: skip


def fault_fields(error: Exception) -> dict[str, Any]:
    """The fault, note and output a failed read's record carries, as `traced` writes them."""
    if isinstance(error, AgentFault):
        output = f"{error.note} ({error.detail})" if error.detail else error.note
        return {"fault": error.code, "note": error.note, "output": output}
    note = f"{type(error).__name__}: {error}"
    return {"fault": INTERNAL, "note": note, "output": note}


def collect(got: Gathered, item: Read) -> None:
    """Keep the read's value and text, or raise what stopped it."""
    if item.error is not None:
        raise item.error
    if item.result is not None:
        got.values[item.step.into] = item.result.value
        got.texts.append((item.step.label, item.result.text))
    if item.soft is not None:
        got.fault_notes.append(item.soft.note)
