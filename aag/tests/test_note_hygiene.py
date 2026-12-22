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
from aag.ports.model import ModelError, ModelRefused
from aag.ports.tools import ToolError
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
    assert gate.finishes[0][2] == "gate_unavailable: the gate could not be reached or failed"
    assert CANARY in str(sink.records)


async def test_gate_unavailable_text_on_report_is_in_the_trace_not_the_finish_note() -> None:
    spec = widget_spec().model_copy(update={"output": "report", "kinds": []})
    gate = UnavailableGate()
    answer = {"action": "report", "title": "t", "body": "b"}
    sink = await run_against(gate, spec, answer)
    assert CANARY not in str(gate.finishes)
    assert gate.finishes[0][2] == "gate_unavailable: the gate could not be reached or failed"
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


class FailingModel:
    def __init__(self, exc: Exception) -> None:
        self._exc = exc

    async def complete(self, request: Any) -> Any:
        raise self._exc


async def run_model(model: Any) -> tuple[FakeGate, MemorySink]:
    gate = FakeGate()
    gate.tasks.append(widget_task())
    sink = MemorySink()
    deps = worker.Deps(gate, FakeTools(WIDGET_TOOLS), model, FakeClock(), sink, "scripted")
    await worker.run(deps, widget_spec())
    return gate, sink


async def test_a_model_error_text_is_in_the_trace_not_the_finish_note() -> None:
    gate, sink = await run_model(FailingModel(ModelError(f"claude exited 1: {CANARY}")))
    assert gate.finishes[0][2] == "model_error: the model call failed"
    assert CANARY in str(sink.records)


async def test_a_model_refusal_ends_in_its_own_fault() -> None:
    gate, _ = await run_model(FailingModel(ModelRefused("the model refused to answer")))
    assert gate.finishes[0][2] == "model_refused: the model refused to answer"


async def test_a_tool_error_text_is_in_the_trace_not_the_finish_note() -> None:
    class Failing(FakeTools):
        async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any:
            raise ToolError(CANARY)

    gate = FakeGate()
    gate.tasks.append(widget_task())
    sink = MemorySink()
    deps = worker.Deps(gate, Failing(WIDGET_TOOLS), ScriptedModel([PROPOSE]), FakeClock(), sink, "scripted")
    await worker.run(deps, widget_spec())
    assert CANARY not in str(gate.finishes)
    assert gate.finishes[0][2] == "tool_error: get_widget failed"
    assert CANARY in str(sink.records)


@pytest.mark.parametrize(
    "answer",
    [
        {"action": "escalate", "note": f"it reads {CANARY}"},
        {"action": "wait", "note": f"it reads {CANARY}"},
        {"action": "escalate", "reason": f"it reads {CANARY}", "note": ""},
        {"action": "wait", "reason": f"it reads {CANARY}"},
    ],
    ids=["escalate-note", "wait-note", "escalate-reason", "wait-reason"],
)
async def test_canary_in_a_wait_or_escalate_answer_is_not_in_the_finish_note(answer: dict[str, Any]) -> None:
    run = await run_widget([answer])
    assert CANARY not in only_note(run)
    assert CANARY in str(run.sink.records)  # the model's text stays in the trace


async def test_the_note_code_is_a_closed_value_and_is_named_in_the_finish_note() -> None:
    run = await run_widget([{"action": "escalate", "note_code": "untrusted_instruction"}])
    assert "(untrusted_instruction)" in only_note(run)
    bad = await run_widget([{"action": "escalate", "note_code": CANARY}])
    assert bad.result is not None and bad.result.fault == "bad_json"
    assert CANARY not in only_note(bad)


async def test_a_proposed_finish_note_names_the_kind_not_the_reason() -> None:
    run = await run_widget([{**PROPOSE, "reason": f"because {CANARY}"}])
    assert only_note(run) == "proposed reset"


async def test_a_reported_finish_note_is_fixed_text() -> None:
    spec = widget_spec().model_copy(update={"output": "report", "kinds": []})
    gate = FakeGate()
    await run_against(gate, spec, {"action": "report", "title": f"t {CANARY}", "body": "b"})
    assert gate.finishes[0][2] == "reported"


async def test_one_failed_propose_is_retried_and_stores_one_proposal() -> None:
    run = await run_widget([PROPOSE], propose_failures=1)
    assert len(run.gate.proposals) == 1
    assert run.result is not None and run.result.fault is None
    assert "denied" not in only_note(run) and "ledger" not in only_note(run)


async def test_a_persistent_gate_failure_is_not_called_a_denial() -> None:
    gate = UnavailableGate()
    sink = await run_against(gate, widget_spec(), PROPOSE)
    note = str(gate.finishes[0][2])
    assert note.endswith("could not be reached or failed")
    assert "denied" not in note and "ledger" not in note
    assert CANARY in str(sink.records)


async def test_a_failed_report_is_tried_once() -> None:
    spec = widget_spec().model_copy(update={"output": "report", "kinds": []})
    gate = FakeGate(report_failures=1)
    await run_against(gate, spec, {"action": "report", "title": "t", "body": "b"})
    assert gate.calls.count("submit_report") == 1
    assert gate.finishes[0][2].startswith("gate_unavailable")
