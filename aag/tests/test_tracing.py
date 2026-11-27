"""Tracing across the process boundary: the traceparent header and the exported span ids."""

from __future__ import annotations

from typing import Any

import pytest
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter

from aag.adapters.mcp_http import McpClient
from aag.adapters.trace_otel import OtelSink
from aag.fakes.gate import FakeGate
from aag.runtime.trace import CURRENT_SPAN
from aag.tests.conftest import PROPOSE, run_widget


def export(records: list[dict[str, Any]]) -> list[Any]:
    exporter = InMemorySpanExporter()
    provider = TracerProvider()
    provider.add_span_processor(SimpleSpanProcessor(exporter))
    sink = OtelSink(provider)
    for record in records:
        sink.emit(record)
    return list(exporter.get_finished_spans())


def test_no_traceparent_outside_a_step() -> None:
    assert "traceparent" not in McpClient("http://x/mcp", "tok").call_headers()


async def test_propose_sends_the_traceparent_of_the_act_step(monkeypatch: pytest.MonkeyPatch) -> None:
    seen: list[tuple[str, str] | None] = []
    original = FakeGate.propose

    async def spy(self: FakeGate, **kwargs: Any) -> Any:
        seen.append(CURRENT_SPAN.get())
        return await original(self, **kwargs)

    monkeypatch.setattr(FakeGate, "propose", spy)
    run = await run_widget([PROPOSE])
    act = next(r for r in run.sink.records if r["name"] == "act")
    assert seen == [(act["trace_id"], act["span_id"])]
    headers = McpClient("http://x/mcp", "tok").call_headers()
    assert "traceparent" not in headers  # the step has ended
    token = CURRENT_SPAN.set((act["trace_id"], act["span_id"]))
    try:
        assert McpClient("http://x/mcp", "tok").call_headers()["traceparent"] == (
            f"00-{act['trace_id']}-{act['span_id']}-01"
        )
    finally:
        CURRENT_SPAN.reset(token)


async def test_exported_spans_keep_the_record_ids(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.delenv("AAG_TRACE_CONTENT", raising=False)
    run = await run_widget([PROPOSE])
    spans = export(run.sink.records)
    by_id = {format(s.context.span_id, "016x"): s for s in spans}
    for record in run.sink.records:
        span = by_id[record["span_id"]]
        assert format(span.context.trace_id, "032x") == record["trace_id"]


async def test_the_proposing_step_names_the_intervention(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.delenv("AAG_TRACE_CONTENT", raising=False)
    run = await run_widget([PROPOSE])
    act = next(r for r in run.sink.records if r["name"] == "act")
    iv_id = act["output"].split()[1]
    spans = export(run.sink.records)
    tagged = [s for s in spans if (s.attributes or {}).get("aag.intervention_id") == iv_id]
    assert [format(s.context.span_id, "016x") for s in tagged] == [act["span_id"]]


async def test_content_is_off_the_spans_unless_asked(monkeypatch: pytest.MonkeyPatch) -> None:
    run = await run_widget([PROPOSE])
    monkeypatch.delenv("AAG_TRACE_CONTENT", raising=False)
    assert all(
        "aag.input" not in (s.attributes or {}) and "aag.output" not in (s.attributes or {})
        for s in export(run.sink.records)
    )
    monkeypatch.setenv("AAG_TRACE_CONTENT", "1")
    assert any("aag.input" in (s.attributes or {}) for s in export(run.sink.records))


async def test_other_spans_on_the_provider_never_get_a_record_id(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    monkeypatch.delenv("AAG_TRACE_CONTENT", raising=False)
    run = await run_widget([PROPOSE])
    provider = TracerProvider()
    sink = OtelSink(provider)
    for record in run.sink.records:
        sink.emit(record)
    other = provider.get_tracer("host").start_span("host work")
    record_ids = {r["span_id"] for r in run.sink.records}
    record_traces = {r["trace_id"] for r in run.sink.records}
    assert format(other.get_span_context().span_id, "016x") not in record_ids
    assert format(other.get_span_context().trace_id, "032x") not in record_traces
