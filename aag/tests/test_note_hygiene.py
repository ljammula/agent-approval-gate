"""A finish note holds only spec-defined or gate-sentinel text: text the model chose never comes back."""

from __future__ import annotations

from typing import Any

import pytest

from aag.adapters.scripted import ScriptedModel
from aag.fakes.clock import FakeClock
from aag.fakes.gate import FakeGate
from aag.fakes.tools import FakeTools
from aag.fakes.trace import MemorySink
from aag.ports.gate import GateUnavailable
from aag.runtime import worker
from aag.tests.conftest import PROPOSE, WIDGET_TOOLS, run_widget, run_with, widget_spec, widget_task

CANARY = "CANARY-ECHO-unit"


def only_note(run: Any) -> str:
    assert len(run.gate.finishes) == 1
    return str(run.gate.finishes[0][2])


async def test_canary_in_a_proposed_kind_is_not_in_the_finish_note() -> None:
    run = await run_widget([{**PROPOSE, "kind": CANARY}])
    assert run.result is not None and run.result.fault == "guardrail"
    assert CANARY not in only_note(run)
    assert "<off-list kind>" in only_note(run)


async def test_a_lowercase_pattern_valid_off_list_kind_is_not_in_the_finish_note() -> None:
    run = await run_widget([{**PROPOSE, "kind": "canary_echo_9f3a"}])
    assert run.result is not None and run.result.fault == "guardrail"
    assert "canary_echo_9f3a" not in only_note(run)
    assert "<off-list kind>" in only_note(run)


async def test_canary_in_an_arg_key_is_not_in_the_finish_note() -> None:
    spec = widget_spec().model_copy(update={"kind_args": {"reset": ["state"]}})
    run = await run_with(
        spec, widget_task(), [{**PROPOSE, "args": {CANARY: "x"}}], {"get_widget": {"result": {"state": "on"}}}
    )
    assert run.result is not None and run.result.fault == "guardrail"
    assert CANARY not in only_note(run)
    assert "missing [state]; 1 unexpected key" in only_note(run)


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


class UnavailableGate(FakeGate):
    async def propose(self, **_: Any) -> Any:
        raise GateUnavailable(f"connect to {CANARY} failed")

    async def submit_report(self, **_: Any) -> Any:
        raise GateUnavailable(f"connect to {CANARY} failed")


async def run_against(gate: FakeGate, spec: Any, answer: dict[str, Any]) -> Any:
    gate.tasks.append(widget_task())
    sink = MemorySink()
    deps = worker.Deps(gate, FakeTools(WIDGET_TOOLS), ScriptedModel([answer]), FakeClock(), sink, "scripted")
    await worker.run(deps, spec)
    return sink


async def test_gate_unavailable_text_on_propose_is_in_the_trace_not_the_finish_note() -> None:
    gate = UnavailableGate()
    sink = await run_against(gate, widget_spec(), PROPOSE)
    assert CANARY not in str(gate.finishes)
    assert gate.finishes[0][2] == "gate_unavailable: the gate could not be reached"
    assert CANARY in str(sink.records)


async def test_gate_unavailable_text_on_report_is_in_the_trace_not_the_finish_note() -> None:
    spec = widget_spec().model_copy(update={"output": "report", "kinds": []})
    gate = UnavailableGate()
    answer = {"action": "report", "title": "t", "body": "b"}
    sink = await run_against(gate, spec, answer)
    assert CANARY not in str(gate.finishes)
    assert gate.finishes[0][2] == "gate_unavailable: the gate could not be reached"
    assert CANARY in str(sink.records)


async def test_an_unexpected_exception_text_is_in_the_trace_not_the_finish_note(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    async def broken(ctx: Any, gathered: Any) -> Any:
        raise KeyError(CANARY)

    monkeypatch.setattr(worker, "decide", broken)
    gate = FakeGate()
    sink = await run_against(gate, widget_spec(), PROPOSE)
    assert CANARY not in str(gate.finishes)
    assert gate.finishes[0][2] == "internal: internal error"
    assert CANARY in str(sink.records)
