"""Ledger memory: the subject's earlier interventions reach the prompt, and only there."""

from __future__ import annotations

from typing import Any

from aag.ports.types import Spec
from aag.tests.conftest import PROPOSE, WIDGET_TOOLS, run_widget, run_with, widget_spec, widget_task


def memory_spec() -> Spec:
    return widget_spec().model_copy(update={"memory": "ledger"})


def entry(kind: str, status: str, created: str, decided: str | None = None) -> dict[str, Any]:
    return {"id": "iv", "kind": kind, "status": status, "created_at": created, "decided_at": decided}


def ledger(*entries: dict[str, Any]) -> dict[str, dict[str, Any]]:
    return {**WIDGET_TOOLS, "list_interventions": {"result": {"interventions": list(entries)}}}


async def test_ledger_lines_reach_the_prompt_as_untrusted_text() -> None:
    spec = memory_spec()
    assert "list_interventions" not in spec.tools  # switching memory on is what allows the call
    tools = ledger(entry("reset", "rejected", "2026-11-20T09:00:00Z", "2026-11-20T09:05:00Z"))
    run = await run_with(spec, widget_task(), [PROPOSE], tools)
    prompt = run.model.requests[0].prompt
    assert (
        "Earlier proposals on this subject:\n<untrusted>reset rejected 2026-11-20T09:05:00Z</untrusted>"
        in prompt
    )
    subject_args = run.tools.calls[1][1]
    assert (run.tools.calls[1][0], subject_args) == (
        "list_interventions",
        {"subject_kind": "widget", "subject_id": "w1"},
    )
    names = [r["name"] for r in run.sink.records]
    assert names == [
        "claim", "read widget", "read ledger", "include", "decide", "check", "act", "finish", "outcome",
    ]  # fmt: skip
    assert run.gate.proposals[0]["expect"] == {"state": "on"}  # nothing was added to the values


async def test_memory_off_makes_no_ledger_call_and_adds_no_text() -> None:
    run = await run_widget([PROPOSE], ledger())
    assert [c[0] for c in run.tools.calls] == ["get_widget"]
    assert "Earlier proposals" not in run.model.requests[0].prompt


async def test_a_failed_ledger_read_does_not_stop_the_run() -> None:
    tools: dict[str, dict[str, Any]] = {**WIDGET_TOOLS, "list_interventions": {"fault": "timeout"}}
    run = await run_with(memory_spec(), widget_task(), [PROPOSE], tools)
    assert run.result is not None and run.result.outcome == "proposed"
    record = next(r for r in run.sink.records if r["name"] == "read ledger")
    assert (record["status"], record["fault"]) == ("fault", "tool_timeout")
    assert "history unavailable" in run.model.requests[0].prompt


async def test_only_the_newest_five_are_rendered() -> None:
    entries = [entry("reset", "rejected", f"2026-11-0{day}T09:00:00Z") for day in range(1, 8)]
    run = await run_with(memory_spec(), widget_task(), [PROPOSE], ledger(*entries))
    prompt = run.model.requests[0].prompt
    assert prompt.count("reset rejected") == 5
    assert "2026-11-07T09:00:00Z" in prompt and "2026-11-03T09:00:00Z" in prompt
    assert "2026-11-02T09:00:00Z" not in prompt
