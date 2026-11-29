"""Pattern: the agent loop (a bounded investigate loop). Sources: Anthropic, "Building effective
agents" (autonomous agents); Yao et al., "ReAct" (reasoning and acting in turns).

Problem: a stuck task does not say which reads it needs, and which one to make next depends on what
the last one returned. A fixed list reads everything, and a loop with no limit never has to stop.

Flow:

    1. choose    the model names the next reads (a plan, checked before any of them runs) and code takes
                 them if the reads left cover them; no names means the model is done
    2. call      each named read is made with the arguments the spec binds, through the tool port
    3. observe   the results go into the gathered values and into the prompt as untrusted text, and the
                 loop asks again

Switch: `investigate:` in the agent spec (the task kinds, `plan`, `max_steps` from 1 to 6, and the
reads with their bound arguments); the default is none: no loop and no extra model call. With
`plan: none` the loop asks for one name per round and checks it only when it is called.

Scenario: a stuck widget may have a failed power feed or a mount that is still settling. The agent
reads the one, sees it is fine, reads the other, and then decides from both. Three reads are the most
it may make; a fourth is a step cap, which sends the task to a person, as does a spent token budget.

Cost: up to `max_steps` + 1 more model calls and `max_steps` more reads on every task of a listed
kind; the cap is the only thing that ends a model that keeps asking, and it ends it by escalating.

Not for: a task whose reads are always the same (use `gather`), or one that needs a read whose
arguments come from a previous read's result.

Eval: aag/tests/test_investigate.py::test_a_round_reads_then_decides_from_the_results,
test_step_cap_escalates, test_token_cap_fires_before_step_cap, test_a_failed_read_is_fatal,
test_without_the_loop_the_model_is_asked_once.

Walk: make walk P=agent_loop
"""

from __future__ import annotations

import json
from dataclasses import dataclass

from aag.runtime import plan, tools
from aag.runtime.faults import GUARDRAIL, STEP_CAP, AgentFault
from aag.runtime.step import Ctx, Gathered, traced

PATTERN = "agent_loop"


@dataclass(frozen=True)
class Read:
    """One read, made: the spec's name for what came back, how it is shown, and the value."""

    into: str
    label: str
    result: tools.ToolResult


def applies(ctx: Ctx) -> bool:
    """Whether this task investigates: the spec has `investigate` and lists the task's kind."""
    loop = ctx.spec.investigate
    return loop is not None and ctx.task.kind in loop.kinds


async def run(ctx: Ctx, gathered: Gathered) -> None:
    while names := await choose(ctx, gathered):
        reads = await call(ctx, gathered, names)
        observe(ctx, gathered, reads)


async def choose(ctx: Ctx, gathered: Gathered) -> list[str]:
    """Step 1: the next reads, by name. With a plan it is written and validated by `planning`; without
    one the model names one read and nothing is checked yet. Then the step cap: a reply longer than the
    reads left (any reply once none are left) is a step_cap fault."""
    loop = plan.loop_of(ctx)
    names = await (
        plan.run(ctx, gathered)
        if loop.plan == plan.PLAN_FIRST
        else plan.write_plan(ctx, gathered, owner=PATTERN)
    )
    with traced(
        ctx, pattern=PATTERN, actor="code", name="choose", mark="[1 choose]", input=json.dumps(names)
    ) as out:  # fmt: skip
        left = loop.max_steps - ctx.steps
        if len(names) > left:
            raise AgentFault(STEP_CAP, f"investigate: step cap of {loop.max_steps} reached")
        out.output = f"{', '.join(names)}; {left - len(names)} read(s) left" if names else "done"
    return names


async def call(ctx: Ctx, gathered: Gathered, names: list[str]) -> list[Read]:
    """Step 2: the reads, one record each, in the sequence named. A failed read is fatal."""
    return [await read(ctx, gathered, name) for name in names]


async def read(ctx: Ctx, gathered: Gathered, name: str) -> Read:
    """One read. A name off the list is refused here too, which is the only place the baseline checks it."""
    loop = plan.loop_of(ctx)
    item = plan.find(loop, name)
    with traced(
        ctx, pattern=PATTERN, actor="tool", name="call", mark="[2 call]",
        input="a tool outside investigate.tools" if item is None else item.tool,
    ) as out:  # fmt: skip
        if item is None:
            raise AgentFault(GUARDRAIL, plan.OFF_LIST)
        args = plan.bound_args(ctx, gathered, item)
        out.tool = {"name": item.tool}
        out.note = f"read {ctx.steps + 1} of {loop.max_steps}"
        ctx.steps += 1
        result = await tools.run(ctx.deps.tools, ctx.spec, item.tool, args, untrusted=True)
        out.output = result.text
    return Read(item.into, item.label, result)


def observe(ctx: Ctx, gathered: Gathered, reads: list[Read]) -> None:
    """Step 3: each result under the spec's name, and in the prompt in place of an earlier read of it."""
    loop = plan.loop_of(ctx)
    with traced(
        ctx, pattern=PATTERN, actor="code", name="observe", mark="[3 observe]",
        input=", ".join(item.into for item in reads),
    ) as out:  # fmt: skip
        owned = {tool.label for tool in loop.tools}  # the loader keeps these apart from every other label
        for item in reads:
            gathered.values[item.into] = item.result.value
            if item.label in owned:  # always so; the loader keeps loop labels apart from all others
                gathered.texts[:] = [t for t in gathered.texts if t[0] != item.label]
            gathered.texts.append((item.label, item.result.text))
        out.output = f"{len(reads)} result(s) added; {ctx.steps} of {loop.max_steps} reads used"
