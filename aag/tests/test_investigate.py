"""The investigate loop: reads named round by round, results into the prompt, and two caps that escalate."""

from __future__ import annotations

from typing import Any

import pytest

from aag.ports.types import Budget
from aag.tests.conftest import PROPOSE, run_with, widget_spec, widget_task
from aag.tests.test_plan import TOOLS, investigated, investigating, read_names


def reply(answer: dict[str, Any], used: int = 0) -> dict[str, Any]:
    return {"reply": answer, "input_tokens": used, "output_tokens": 0}


async def test_a_round_reads_then_decides_from_the_results() -> None:
    run = await investigated([{"next": ["get_mount"]}, {"next": []}, PROPOSE])
    assert run.result is not None and run.result.outcome == "proposed"
    assert run.tools.calls[1] == ("get_mount", {"id": "m-1"}, 10)  # the argument is bound in the spec
    assert [r.step for r in run.model.requests] == ["plan", "plan", "decide"]
    decide = run.model.requests[-1].prompt
    assert 'Mount state:\n<untrusted>{"id": "m-1", "mount": "loose"}</untrusted>' in decide
    assert "Feed state:" not in decide
    plan_two = run.model.requests[1].prompt
    assert "Already read: get_mount" in plan_two and "(2 left)" in plan_two  # the second round sees the first


async def test_the_loop_records_its_three_steps_in_sequence() -> None:
    run = await investigated([{"next": ["get_feed"]}, {"next": []}, PROPOSE])
    own = [(r["name"], r["mark"]) for r in run.sink.records if r["pattern"] == "agent_loop"]
    assert own == [
        ("choose", "[1 choose]"), ("call", "[2 call]"), ("observe", "[3 observe]"), ("choose", "[1 choose]")
    ]  # fmt: skip
    names = [r["name"] for r in run.sink.records]
    assert names.index("observe") < names.index("decide")


async def test_a_repeated_read_replaces_the_earlier_text_in_the_prompt() -> None:
    changed = [{"next": ["get_feed"]}, {"next": ["get_feed"]}, {"next": []}, PROPOSE]
    run = await investigated(changed)
    decide = run.model.requests[-1].prompt
    assert decide.count("Feed state:") == 1
    assert "The widget as it is now:" in decide  # a section the loop does not own is left alone
    assert read_names(run).count("get_feed") == 2


async def test_step_cap_escalates() -> None:
    answers = [{"next": ["get_feed"]}] * 4  # a fourth round of one read, with three allowed
    run = await investigated(answers)
    assert run.result is not None and (run.result.outcome, run.result.fault) == ("escalated", "step_cap")
    assert read_names(run).count("get_feed") == 3
    assert [r.step for r in run.model.requests] == ["plan"] * 4  # at most max_steps + 1 model calls
    assert run.gate.finishes[0][2] == "step_cap: investigate: step cap of 3 reached"
    assert run.gate.proposals == []


async def test_a_plan_longer_than_the_reads_left_is_a_step_cap_before_any_read() -> None:
    run = await investigated([{"next": ["get_feed", "get_mount"]}], investigating(max_steps=1))
    assert run.result is not None and run.result.fault == "step_cap"
    assert read_names(run) == ["get_widget"]
    assert run.gate.finishes[0][2] == "step_cap: investigate: step cap of 1 reached"


async def test_token_cap_fires_before_step_cap() -> None:
    spec = investigating(budget=Budget(task_tokens=1000, tiers={"investigate": "large"}))
    answers = [reply({"next": ["get_feed"]}, 600), reply({"next": ["get_feed"]}, 600), {"next": ["get_feed"]}]
    run = await investigated(answers, spec)
    assert run.result is not None and (run.result.outcome, run.result.fault) == ("escalated", "token_cap")
    assert read_names(run).count("get_feed") == 2  # two reads of three, then the token cap
    assert [r.step for r in run.model.requests] == ["plan", "plan"]  # the third round was never asked
    assert {r.tier for r in run.model.requests} == {"large"}  # the plan call runs on the investigate tier


@pytest.mark.parametrize("fault", ["timeout", "error"])
async def test_a_failed_read_is_fatal(fault: str) -> None:
    tools = {**TOOLS, "get_feed": {"fault": fault}}
    run = await investigated([{"next": ["get_feed"]}, {"next": []}, PROPOSE], tools=tools)
    assert run.result is not None and run.result.outcome == "escalated"
    assert run.result.fault == ("tool_timeout" if fault == "timeout" else "tool_error")
    assert [r.step for r in run.model.requests] == ["plan"]  # nothing was asked after the failure


async def test_a_task_kind_the_loop_does_not_list_is_not_investigated() -> None:
    spec = investigating()
    assert spec.investigate is not None
    other = spec.model_copy(
        update={"investigate": spec.investigate.model_copy(update={"kinds": ["elsewhere"]})}
    )
    run = await run_with(other, widget_task(), [PROPOSE], TOOLS)
    assert [r.step for r in run.model.requests] == ["decide"]


async def test_without_the_loop_the_model_is_asked_once() -> None:
    run = await run_with(widget_spec(), widget_task(), [PROPOSE], TOOLS)
    assert [r.step for r in run.model.requests] == ["decide"]
    assert read_names(run) == ["get_widget"]
