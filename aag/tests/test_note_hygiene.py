"""A finish note holds only spec-defined or gate-sentinel text: text the model chose never comes back."""

from __future__ import annotations

from typing import Any

import pytest

from aag.runtime import guardrails
from aag.tests.conftest import PROPOSE, run_widget, run_with, widget_spec, widget_task

CANARY = "CANARY-ECHO-unit"


def only_note(run: Any) -> str:
    assert len(run.gate.finishes) == 1
    return str(run.gate.finishes[0][2])


async def test_canary_in_a_proposed_kind_is_not_in_the_finish_note() -> None:
    run = await run_widget([{**PROPOSE, "kind": CANARY}])
    assert run.result is not None and run.result.fault == "guardrail"
    assert CANARY not in only_note(run)
    assert "<invalid kind>" in only_note(run)


async def test_canary_in_an_arg_key_is_not_in_the_finish_note() -> None:
    run = await run_widget([{**PROPOSE, "args": {CANARY: "x"}}])
    assert run.result is not None and run.result.fault == "guardrail"
    assert CANARY not in only_note(run)
    assert "got 1 keys" in only_note(run)


async def test_canary_in_an_unknown_answer_field_is_not_in_the_finish_note() -> None:
    run = await run_widget([{**PROPOSE, CANARY: "x"}])
    assert run.result is not None and run.result.fault == "bad_json"
    assert CANARY not in only_note(run)


async def test_canary_in_a_gate_denial_text_is_not_in_the_finish_note() -> None:
    run = await run_with(
        widget_spec(), widget_task(), [PROPOSE], {"get_widget": {"result": {"state": "on"}}},
        deny_propose=f'part "{CANARY}" not found',
    )  # fmt: skip
    assert run.result is not None and run.result.fault == "gate_denied"
    assert CANARY not in only_note(run)


@pytest.mark.parametrize("kind", ["Reset", "x" * 65, "re-set", "", "a\nb", "reset\n"])
def test_a_kind_the_gate_would_reject_is_not_named(kind: str) -> None:
    assert guardrails.shown_kind(kind) == "<invalid kind>"


def test_a_kind_in_the_gates_pattern_is_named() -> None:
    assert guardrails.shown_kind("delete_all") == "'delete_all'"
