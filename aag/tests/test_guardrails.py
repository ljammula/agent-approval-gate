from __future__ import annotations

import pytest

from aag.runtime import guardrails
from aag.runtime.decision import Decision
from aag.runtime.faults import AgentFault
from aag.tests.conftest import widget_spec


@pytest.mark.parametrize(
    ("field", "limit"),
    [("reason", 500), ("note", 600), ("title", 120), ("body", 8000)],
)
def test_text_bounds(field: str, limit: int) -> None:
    with pytest.raises(AgentFault) as exc:
        guardrails.check_bounds(Decision(action="wait", **{field: "x" * (limit + 1)}))
    assert exc.value.code == "guardrail"


def test_evidence_item_count_and_length_bounds() -> None:
    with pytest.raises(AgentFault) as exc:
        guardrails.check_bounds(Decision(action="wait", evidence=["x"] * 11))
    assert exc.value.note == "guardrail: evidence is more than 10 items of 300 characters"
    with pytest.raises(AgentFault):
        guardrails.check_bounds(Decision(action="wait", evidence=["x" * 301]))


def test_expect_value_bound() -> None:
    spec = widget_spec().model_copy(update={"expect": {"state": "widget.state"}})
    with pytest.raises(AgentFault) as exc:
        guardrails.run(spec, Decision(action="propose", kind="reset"), {"widget": {"state": "x" * 201}})
    assert exc.value.note == "guardrail: expect 'state' is longer than 200 characters"


def test_off_list_kind_is_refused() -> None:
    with pytest.raises(AgentFault) as exc:
        guardrails.run(widget_spec(), Decision(action="propose", kind="delete"), {})
    assert exc.value.note == "guardrail: kind <off-list kind> is not in this agent's kinds ['reset']"


@pytest.mark.parametrize(
    ("args", "tail"),
    [
        ({"state": "on", "extra": "value"}, "1 unexpected key"),
        ({"state": "on", "a": 1, "b": 2}, "2 unexpected keys"),
        ({}, "missing [state]"),
        ({"other": 1}, "missing [state]; 1 unexpected key"),
    ],
)
def test_kind_args_require_exact_keys(args: dict[str, object], tail: str) -> None:
    spec = widget_spec().model_copy(update={"kind_args": {"reset": ["state"]}})
    with pytest.raises(AgentFault) as exc:
        guardrails.run(spec, Decision(action="propose", kind="reset", args=args), {})
    assert exc.value.note == f"guardrail: kind 'reset' args must be exactly [state]; {tail}"


def test_missing_expect_path_is_refused() -> None:
    spec = widget_spec().model_copy(update={"expect": {"state": "widget.state"}})
    with pytest.raises(AgentFault) as exc:
        guardrails.run(spec, Decision(action="propose", kind="reset"), {"widget": {}})
    assert exc.value.code == "guardrail"
