"""Pattern: resource-aware optimization (a model tier per step, task token and time caps). Sources: Gulli,
"Agentic Design Patterns" (Resource-Aware Optimization); Anthropic, "Building effective agents"
(cost and latency trade-offs).

Problem: every model step runs on the same model, and one task that loops, retries or votes can spend
without limit, because nothing adds up what it has used.

Flow:

    1. pick tier   the step's tier comes from the spec's `tiers`, else from `model_tier`; code
                   picks it, the model never does
    2. check cap   stop if reported tokens have reached task_tokens
    3. check time  record elapsed worker time since work began, including gathering, as
                   `<elapsed> of <cap> s`. Let the first model step run even if gathering
                   spent the budget. Stop later steps at or above task_seconds.

Switch: `budget: {task_seconds: 30}` sets a time cap in positive finite seconds. Set task_tokens
instead or alongside it. Optional `tiers` maps step names to model tiers. Without a budget all
steps use the default tier and skip both checks.

Scenario: a widget task reads a note, extracts a claim, decides, and has its draft checked. The cheap
steps (extract, evaluate) run on the small tier and the decision on the large one. If the extract
alone reports more than the cap, the task is escalated before the decide step is asked.

Cost: one tier record and one record per configured check reached before each model step.
Tokens win ties. Only tokens are checked again after a batch of calls. A step can overshoot
either cap because the worker never cancels calls to enforce a budget. A model port that
reports no tokens leaves the token cap inert. The scripted model reports what the case says.
`claude -p` is counted as
`input_tokens + cache_creation_input_tokens + output_tokens`, not `cache_read_input_tokens` (cheap
re-use of an earlier call's cache, which would count a vote's repeated prompt n times over);
`codex exec` as `input_tokens - cached_input_tokens + cache_write_input_tokens + output_tokens` (its own
agent prompt is about 17k tokens, served from cache on a repeat); a local model as prompt minus cached
prompt tokens plus completion tokens.

Not for: work where the smallest model is already failing, or a task whose one step is the whole cost.

Eval: aag/tests/test_budget.py::test_a_spent_task_stops_before_the_next_model_step,
test_each_step_runs_on_its_tier, test_the_cap_counts_every_reply_the_model_reports,
test_time_cap_before_revision, test_time_includes_gather_but_first_step_runs,
test_exact_fractional_time_cap, test_final_step_can_exceed_time_cap, test_both_caps,
test_time_checked_once_per_vote.

Walk: make walk P=resource_aware
"""

from __future__ import annotations

from aag.runtime.faults import TIME_CAP, TOKEN_CAP, AgentFault
from aag.runtime.step import Ctx, traced

PATTERN = "resource_aware"


def run(ctx: Ctx, step: str) -> str:
    """The tier for a model step, or a fault when either task cap is spent. Called once
    per model step (once for a whole vote); with no `budget` it is `model_tier` and writes nothing."""
    if ctx.spec.budget is None:
        return ctx.spec.model_tier
    tier = pick_tier(ctx, step)
    check_cap(ctx, step)
    if ctx.spec.budget.task_seconds is not None:
        check_time(ctx, step, ctx.spec.budget.task_seconds)
    return tier


def stop_if_spent(ctx: Ctx, after: str) -> None:
    """Raise token_cap when the tokens spent have reached the cap; for a step that made several calls."""
    budget = ctx.spec.budget
    if budget is not None and budget.task_tokens is not None and ctx.spent >= budget.task_tokens:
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
    if budget is None or budget.task_tokens is None:
        return
    cap = budget.task_tokens
    with traced(
        ctx, pattern=PATTERN, actor="code", name="check cap", mark="[2 check cap]",
        input=f"{ctx.spent} of {cap} tokens spent",
    ) as out:  # fmt: skip
        if ctx.spent >= cap:
            raise AgentFault(
                TOKEN_CAP, f"token cap: spent before step {step}", f"{ctx.spent} of {cap} tokens"
            )
        out.output = "under the cap"


def check_time(ctx: Ctx, step: str, cap: float) -> None:
    """Step 3: count all work, including gather, but always admit the first model step."""
    assert ctx.started_at is not None
    elapsed = (ctx.deps.clock.now() - ctx.started_at).total_seconds()
    usage = f"{str(elapsed).removesuffix('.0')} of {str(cap).removesuffix('.0')} s"
    with traced(
        ctx, pattern=PATTERN, actor="code", name="check time", mark="[3 check time]", input=usage
    ) as out:  # fmt: skip
        if not ctx.model_started:
            ctx.model_started = True
            out.output = "first step"
        elif elapsed >= cap:
            raise AgentFault(TIME_CAP, f"time cap: spent before step {step}", usage)
        else:
            out.output = "under the cap"
