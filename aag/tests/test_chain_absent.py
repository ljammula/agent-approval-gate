"""Prompt chain: an absent-able claim field, and the critic seeing what decide saw."""

from __future__ import annotations

from typing import Any

import pytest

from aag.ports.types import Reflect, Spec
from aag.runtime.reflect import facts_of
from aag.runtime.step import Gathered
from aag.tests.conftest import PROPOSE, run_with, widget_task
from aag.tests.test_prompt_chain import CHAIN, TOOLS, chain_spec, chained, requests_by_step

ABSENT_CHAIN = {
    **CHAIN,
    "fields": {**CHAIN["fields"], "count": {"integer": {"min": 0, "max": 100}, "absent": True}},
}


def absent_spec() -> Spec:
    return Spec.model_validate({**chain_spec().model_dump(), "chain": ABSENT_CHAIN})


async def test_a_null_claim_is_unstated_and_not_a_mismatch() -> None:
    run = await run_with(absent_spec(), widget_task(), [{"state": "on", "count": None}, PROPOSE], TOOLS)
    asked = requests_by_step(run)
    assert '"check": {"count": "unstated", "state": "match"}' in asked["decide"].prompt
    assert "mismatch" not in asked["decide"].prompt
    assert asked["extract"].schema["properties"]["count"]["type"] == ["integer", "null"]
    assert "null" in asked["extract"].system


async def test_a_stated_value_that_differs_still_mismatches_when_absent_is_allowed() -> None:
    run = await run_with(absent_spec(), widget_task(), [{"state": "on", "count": 4}, PROPOSE], TOOLS)
    assert '"count": "mismatch"' in requests_by_step(run)["decide"].prompt


async def test_null_is_refused_for_a_field_that_is_not_absent_able() -> None:
    run = await chained([{"state": "on", "count": None}])
    assert run.result is not None and run.result.fault == "bad_json"


@pytest.mark.parametrize("claim", [{"state": "on", "count": 3}, {"state": "off", "count": None}])
async def test_the_critic_sees_each_fact_as_decide_saw_it(claim: dict[str, Any]) -> None:
    spec = absent_spec().model_copy(update={"reflect": Reflect()})
    critic = {
        "step": "evaluate",
        "reply": {"items": [{"evidence": 0, "source": "claim"}], "reason_supported": True},
    }
    run = await run_with(spec, widget_task(), [claim, {**PROPOSE, "evidence": ["claim"]}, critic], TOOLS)
    asked = requests_by_step(run)
    decide, evaluate = asked["decide"].prompt, asked["evaluate"].prompt
    shown = decide.split("Extracted claim:\n")[1].split("</untrusted>")[0] + "</untrusted>"
    assert f"claim: {shown}" in evaluate
    assert '"check"' in shown


def test_facts_of_gives_the_shown_text_for_every_name_decide_showed() -> None:
    gathered = Gathered(values={"claim": {"count": 3}, "widget": {"id": "w1"}})
    gathered.shown["claim"] = {"claim": {"count": 3}, "check": {"count": "match"}}
    facts = facts_of(gathered)
    assert facts["claim"] == gathered.shown["claim"] and facts["widget"] == {"id": "w1"}
    assert gathered.values["claim"] == {"count": 3}  # retrieval and the vote still read the plain claim
