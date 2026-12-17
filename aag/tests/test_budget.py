"""Resource awareness: a tier per step, and task caps that stop a task before its next model step."""

from __future__ import annotations

import json
from typing import Any

import pytest

from aag.adapters.scripted import ScriptedModel
from aag.fakes.clock import FakeClock
from aag.fakes.tools import FakeTools
from aag.ports.model import ModelError, ModelReply, ModelRequest
from aag.ports.types import Budget, Reflect, Spec, Vote
from aag.runtime import patterns
from aag.tests.conftest import PROPOSE, WIDGET_TOOLS, Run, run_with, widget_spec, widget_task
from aag.tests.test_reflect import DRAFT, REDRAFT, critic, steps

GROUNDED = {
    "step": "evaluate",
    "reply": {"items": [{"evidence": 0, "source": "widget"}], "reason_supported": True},
}


def budgeted(cap: int, tiers: dict[str, str] | None = None, **more: Any) -> Spec:
    budget = Budget(task_tokens=cap, tiers=tiers or {})
    return widget_spec().model_copy(update={"budget": budget, "reflect": Reflect(), **more})


def reply(answer: dict[str, Any], used_in: int = 0, used_out: int = 0) -> dict[str, Any]:
    return {"reply": answer, "input_tokens": used_in, "output_tokens": used_out}


async def test_each_step_runs_on_its_tier() -> None:
    spec = budgeted(10_000, {"decide": "large", "evaluate": "small"})
    run = await run_with(spec, widget_task(), [PROPOSE, GROUNDED], WIDGET_TOOLS)
    assert [(r.step, r.tier) for r in run.model.requests] == [("decide", "large"), ("evaluate", "small")]
    picked = [r["output"] for r in run.sink.records if r["name"] == "pick tier"]
    assert picked == ["tier large", "tier small"]
    assert not any(r["name"] == "check time" for r in run.sink.records)


async def test_a_step_with_no_tier_uses_the_specs_model_tier() -> None:
    run = await run_with(
        budgeted(10_000, {"decide": "large"}), widget_task(), [PROPOSE, GROUNDED], WIDGET_TOOLS
    )
    assert [r.tier for r in run.model.requests] == ["large", widget_spec().model_tier]


async def test_a_spent_task_stops_before_the_next_model_step() -> None:
    run = await run_with(budgeted(600), widget_task(), [reply(PROPOSE, 500, 100), GROUNDED], WIDGET_TOOLS)
    assert run.result is not None and (run.result.outcome, run.result.fault) == ("escalated", "token_cap")
    assert [r.step for r in run.model.requests] == ["decide"]  # evaluate was never asked
    assert any(r["note"] == "token cap: spent before step evaluate" for r in run.sink.records)
    assert run.gate.proposals == []


async def test_a_task_under_its_cap_goes_on() -> None:
    run = await run_with(budgeted(601), widget_task(), [reply(PROPOSE, 500, 100), GROUNDED], WIDGET_TOOLS)
    assert run.result is not None and run.result.outcome == "proposed"


async def test_the_first_step_always_runs_and_may_overshoot() -> None:
    spec = widget_spec().model_copy(update={"budget": Budget(task_tokens=1)})
    run = await run_with(spec, widget_task(), [reply(PROPOSE, 5000, 5000)], WIDGET_TOOLS)
    assert run.result is not None and run.result.outcome == "proposed"  # nothing came after the overshoot


async def test_the_cap_counts_every_reply_the_model_reports() -> None:
    spec = budgeted(250, vote=Vote(n=3, agree=3))
    ballots = [reply(PROPOSE, 80, 20)] * 3
    run = await run_with(spec, widget_task(), [*ballots, GROUNDED], WIDGET_TOOLS)
    assert run.result is not None and run.result.fault == "token_cap"  # 3 x 100 = 300 >= 250
    spec = budgeted(301, vote=Vote(n=3, agree=3))
    run = await run_with(spec, widget_task(), [*ballots, GROUNDED], WIDGET_TOOLS)
    assert run.result is not None and run.result.outcome == "proposed"


async def test_a_vote_picks_its_tier_and_checks_the_cap_once() -> None:
    spec = budgeted(10_000, vote=Vote(n=3, agree=3))
    run = await run_with(spec, widget_task(), [PROPOSE] * 3 + [GROUNDED], WIDGET_TOOLS)
    picked = [r["input"] for r in run.sink.records if r["name"] == "pick tier"]
    assert picked == ["step decide", "step evaluate"]


async def test_with_no_budget_nothing_is_recorded_and_nothing_is_capped() -> None:
    run = await run_with(widget_spec(), widget_task(), [reply(PROPOSE, 10**9, 10**9)], WIDGET_TOOLS)
    assert run.result is not None and run.result.outcome == "proposed"
    assert not [r for r in run.sink.records if r["pattern"] == "resource_aware"]
    assert run.model.requests[0].tier == widget_spec().model_tier


async def test_without_the_budget_there_is_no_cap_and_one_tier() -> None:
    off = patterns.without(budgeted(600, {"decide": "large"}), "resource_aware")
    run = await run_with(off, widget_task(), [reply(PROPOSE, 5000, 5000), GROUNDED], WIDGET_TOOLS)
    assert run.result is not None and run.result.outcome == "proposed"
    assert {r.tier for r in run.model.requests} == {widget_spec().model_tier}


def test_a_budget_naming_a_step_with_no_model_call_is_refused() -> None:
    with pytest.raises(ValueError, match="no model"):
        Budget(task_tokens=10, tiers={"claim": "small"})
    with pytest.raises(ValueError):
        Budget(task_tokens=0)


async def test_the_scripted_model_reports_the_tokens_an_entry_gives() -> None:
    model = ScriptedModel([reply({"a": 1}, 7, 3), {"a": 2}, "plain"])
    request = ModelRequest(system="s", prompt="p", schema=None, tier="small", step="decide")
    first, second, third = [await model.complete(request) for _ in range(3)]
    assert (first.text, first.input_tokens, first.output_tokens) == ('{"a": 1}', 7, 3)
    assert (second.text, second.input_tokens, third.text, third.output_tokens) == ('{"a": 2}', 0, "plain", 0)


async def test_a_scripted_answer_for_another_step_fails_at_once() -> None:
    model = ScriptedModel([GROUNDED])
    with pytest.raises(ModelError, match="for step 'evaluate', asked for 'decide'"):
        await model.complete(ModelRequest(system="s", prompt="p", schema=None, tier="small", step="decide"))
    assert json.dumps(GROUNDED["reply"])  # the entry is plain data


def test_a_spec_lists_every_tier_it_can_ask_for() -> None:
    assert budgeted(10, {"decide": "large"}).tiers_used == {widget_spec().model_tier, "large"}


async def timed_run(
    seconds: float,
    answers: list[Any],
    *,
    delay: float = 0,
    gather: float = 0,
    tokens: int | None = None,
    **options: Any,
) -> Run:
    clock = FakeClock(tick_ms=0)

    class SlowModel(ScriptedModel):
        async def complete(self, request: ModelRequest) -> ModelReply:
            await clock.sleep(delay)
            return await super().complete(request)

    class SlowTools(FakeTools):
        async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any:
            await clock.sleep(gather)
            return await super().call(name, args, timeout_s)

    caps = {"task_seconds": seconds}
    if tokens is not None:
        caps["task_tokens"] = tokens
    spec = widget_spec().model_copy(
        update={"budget": Budget.model_validate(caps), "reflect": Reflect(), **options}
    )
    return await run_with(
        spec, widget_task(), [], {}, clock=clock, model=SlowModel(answers), fake_tools=SlowTools(WIDGET_TOOLS)
    )


def assert_stopped(run: Run, fault: str = "time_cap") -> None:
    assert run.result is not None and (run.result.outcome, run.result.fault) == ("escalated", fault)
    assert not run.result.left_claimed
    assert run.gate.finishes[0][:2] == ("t1", "escalated")
    assert not run.gate.proposals
    checks = [r for r in run.sink.records if r["pattern"] == "resource_aware"]
    assert checks[-1]["fault"] == fault


def time_inputs(run: Run) -> list[str]:
    return [r["input"] for r in run.sink.records if r["name"] == "check time"]


async def test_time_cap_before_revision() -> None:
    answers = [DRAFT, critic("widget", "none"), REDRAFT, critic("widget")]
    run = await timed_run(30, answers, delay=20)
    assert steps(run) == ["decide", "evaluate"]
    assert time_inputs(run) == ["0 of 30 s", "20 of 30 s", "40 of 30 s"]
    assert_stopped(run)
    run = await timed_run(90, answers, delay=20)
    assert steps(run) == ["decide", "evaluate", "optimize", "evaluate"]
    assert run.result is not None and run.result.outcome == "proposed"


async def test_time_includes_gather_but_first_step_runs() -> None:
    run = await timed_run(1, [PROPOSE, GROUNDED], gather=2)
    assert steps(run) == ["decide"]
    assert time_inputs(run) == ["2 of 1 s", "2 of 1 s"]
    assert_stopped(run)


async def test_exact_fractional_time_cap() -> None:
    run = await timed_run(0.25, [PROPOSE, GROUNDED], delay=0.25)
    assert steps(run) == ["decide"]
    assert time_inputs(run)[-1] == "0.25 of 0.25 s"
    assert_stopped(run)


async def test_final_step_can_exceed_time_cap() -> None:
    run = await timed_run(1, [PROPOSE], delay=2, reflect=None)
    assert run.result is not None and run.result.outcome == "proposed"
    assert time_inputs(run) == ["0 of 1 s"]


@pytest.mark.parametrize(
    ("used", "delay", "fault"), [(1, 0, "token_cap"), (0, 1, "time_cap"), (1, 1, "token_cap")]
)
async def test_both_caps(used: int, delay: int, fault: str) -> None:
    run = await timed_run(1, [reply(PROPOSE, used), GROUNDED], delay=delay, tokens=1)
    assert steps(run) == ["decide"]
    assert_stopped(run, fault)


async def test_time_checked_once_per_vote() -> None:
    run = await timed_run(1, [PROPOSE] * 3 + [GROUNDED], delay=1, vote=Vote(n=3, agree=3))
    assert steps(run) == ["decide"] * 3
    assert time_inputs(run) == ["0 of 1 s", "3 of 1 s"]
    assert_stopped(run)
