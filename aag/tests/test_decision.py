from __future__ import annotations

import json

import pytest

from aag.runtime import decision
from aag.runtime.faults import AgentFault
from aag.tests.conftest import widget_spec


def note_of_bad(answer: dict[str, object]) -> str:
    with pytest.raises(AgentFault) as exc:
        decision.parse(json.dumps(answer), widget_spec())
    return exc.value.note


def test_an_evidence_item_error_names_the_item_index() -> None:
    note = note_of_bad({"action": "wait", "evidence": [7]})
    assert "('evidence', 0)" in note


def test_an_unknown_field_is_never_named() -> None:
    note = note_of_bad({"action": "wait", "CANARY-ECHO-x": 1})
    assert "<unknown field>" in note and "CANARY" not in note


def test_a_model_chosen_key_under_args_is_never_named() -> None:
    note = note_of_bad({"action": "wait", "args": "CANARY-ECHO-x"})
    assert "CANARY" not in note
