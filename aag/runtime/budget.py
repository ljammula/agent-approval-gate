"""Pattern: resource-aware optimization (a model tier per step, a token cap per task). Sources: Gulli,
"Agentic Design Patterns" (Resource-Aware Optimization); Anthropic, "Building effective agents"
(cost and latency trade-offs).

Problem: every model step runs on the same model, and one task that loops, retries or votes can spend
without limit, because nothing adds up what it has used.

Flow:

    1. pick tier   the step's tier comes from the spec's `tiers`, else from `model_tier`; code
                   picks it, the model never does
    2. check cap   the tokens the model has reported for this task so far are compared with the
                   cap; a task that has spent it stops before the next model step

Switch: `budget: {task_tokens: <n>, tiers: {<step>: <tier>}}` in the agent spec; the default is none:
no cap and one tier. The steps that call a model are extract, decide, evaluate, optimize and investigate (the
plan call of the investigate loop).

Scenario: a widget task reads a note, extracts a claim, decides, and has its draft checked. The cheap
steps (extract, evaluate) run on the small tier and the decision on the large one. If the extract
alone reports more than the cap, the task is escalated before the decide step is asked.

Cost: two records per model step; the cap is checked before a step, and again after a vote's calls
return, so one step (or one vote of n calls) can overshoot it. A model port that reports no tokens
leaves the cap inert. The scripted model reports what the case says; `claude -p` is counted as
`input_tokens + cache_creation_input_tokens + output_tokens`, not `cache_read_input_tokens` (cheap
re-use of an earlier call's cache, which would count a vote's repeated prompt n times over);
`codex exec` as `input_tokens - cached_input_tokens + cache_write_input_tokens + output_tokens` (its own
agent prompt is about 17k tokens, served from cache on a repeat); a local model as prompt minus cached
prompt tokens plus completion tokens.

Not for: work where the smallest model is already failing, or a task whose one step is the whole cost.

Eval: aag/tests/test_budget.py::test_a_spent_task_stops_before_the_next_model_step,
test_each_step_runs_on_its_tier, test_the_cap_counts_every_reply_the_model_reports.

Walk: make walk P=resource_aware
"""

from __future__ import annotations

from aag.runtime.faults import TOKEN_CAP, AgentFault
from aag.runtime.step import Ctx, traced

PATTERN = "resource_aware"


def run(ctx: Ctx, step: str) -> str:
    """The tier for a model step, or a token_cap fault when the task has spent its tokens. Called once
    per model step (once for a whole vote); with no `budget` it is `model_tier` and writes nothing."""
    if ctx.spec.budget is None:
        return ctx.spec.model_tier
    tier = pick_tier(ctx, step)
    check_cap(ctx, step)
    return tier


def stop_if_spent(ctx: Ctx, after: str) -> None:
    """Raise token_cap when the tokens spent have reached the cap; for a step that made several calls."""
    budget = ctx.spec.budget
    if budget is not None and ctx.spent >= budget.task_tokens:
        raise AgentFault(
            TOKEN_CAP, f"token cap: spent by {after}", f"{ctx.spent} of {budget.task_tokens} tokens"
        )


def pick_tier(ctx: Ctx, step: str) -> str:
    """Step 1: the tier the spec names for this step, else the default."""
    budget = ctx.spec.budget
    tiers = budget.tiers if budget is not None else {}
    with traced(
        ctx, pattern=PATTERN, actor="code", name="pick tier", mark="[1 pick tier]", input=f"step {step}"
    ) as out:  # fmt: skip
        tier = tiers.get(step, ctx.spec.model_tier)
        out.output = f"tier {tier}"
    return tier


def check_cap(ctx: Ctx, step: str) -> None:
    """Step 2: stop when the tokens spent so far have reached the cap. The first step always runs."""
    budget = ctx.spec.budget
    cap = budget.task_tokens if budget is not None else 0
    with traced(
        ctx, pattern=PATTERN, actor="code", name="check cap", mark="[2 check cap]",
        input=f"{ctx.spent} of {cap} tokens spent",
    ) as out:  # fmt: skip
        if budget is not None and ctx.spent >= cap:
            raise AgentFault(
                TOKEN_CAP, f"token cap: spent before step {step}", f"{ctx.spent} of {cap} tokens"
            )
        out.output = "under the cap"
