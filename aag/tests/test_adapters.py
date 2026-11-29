"""The small adapters: scripted file, JSONL sinks, MCP result decoding, OTel spans."""

from __future__ import annotations

import io
import json
from pathlib import Path

import pytest
from mcp.types import CallToolResult, TextContent

from aag.adapters.mcp_http import McpClient, McpGate, McpTools, ToolRefused, result_value
from aag.adapters.scripted import ScriptedModel
from aag.adapters.trace_jsonl import DirSink, StdoutSink
from aag.ports.gate import GateDenied
from aag.ports.model import ModelError, ModelRequest
from aag.ports.tools import ToolError
from aag.ports.types import Intervention, Subject

REQ = ModelRequest("s", "p", None, "small", "decide")


def text(s: str, error: bool = False) -> CallToolResult:
    return CallToolResult(content=[TextContent(type="text", text=s)], is_error=error)


def test_result_prefers_structured_content_then_text_json_then_text() -> None:
    structured = CallToolResult(content=[TextContent(type="text", text="{}")], structured_content={"a": 1})
    assert result_value(structured) == {"a": 1}
    assert result_value(text('{"b": 2}')) == {"b": 2}
    assert result_value(text("plain")) == "plain"


def test_is_error_raises_with_the_text() -> None:
    with pytest.raises(ToolRefused, match="no such widget"):
        result_value(text("no such widget", error=True))


class ProposeReplyClient(McpClient):
    def __init__(self, reply: dict[str, str]) -> None:
        self.reply = reply

    async def call(self, name: str, args: dict[str, object], timeout_s: float) -> object:
        assert name == "propose"
        return self.reply


async def test_mcp_gate_denied_proposal_raises_with_outcome() -> None:
    gate = McpGate(ProposeReplyClient({"id": "i1", "status": "denied", "outcome": "invalid args"}))

    with pytest.raises(GateDenied, match="invalid args"):
        await gate.propose(
            kind="reset",
            subject=Subject(kind="widget", id="w1"),
            reason="r",
            evidence=[],
            expect={},
            args={},
            client_key="t1:reset",
        )


async def test_mcp_gate_denied_proposal_without_outcome_uses_fallback() -> None:
    gate = McpGate(ProposeReplyClient({"id": "i1", "status": "denied", "outcome": ""}))

    with pytest.raises(GateDenied, match="^proposal denied$"):
        await gate.propose(
            kind="reset",
            subject=Subject(kind="widget", id="w1"),
            reason="r",
            evidence=[],
            expect={},
            args={},
            client_key="t1:reset",
        )


async def test_mcp_gate_pending_proposal_returns_intervention() -> None:
    gate = McpGate(ProposeReplyClient({"id": "i1", "status": "pending_approval"}))

    intervention = await gate.propose(
        kind="reset",
        subject=Subject(kind="widget", id="w1"),
        reason="r",
        evidence=[],
        expect={},
        args={},
        client_key="t1:reset",
    )

    assert isinstance(intervention, Intervention)
    assert intervention.id == "i1"
    assert intervention.status == "pending_approval"


async def test_scripted_file_and_exhaustion(tmp_path: Path) -> None:
    f = tmp_path / "s.yaml"
    f.write_text("answers:\n  - {action: wait}\n  - plain text\n  - {fault: model_error}\n")
    model = ScriptedModel.from_file(f)
    assert json.loads((await model.complete(REQ)).text) == {"action": "wait"}
    assert (await model.complete(REQ)).text == "plain text"
    with pytest.raises(ModelError, match="scripted fault"):
        await model.complete(REQ)
    with pytest.raises(ModelError, match="no answer left"):
        await model.complete(REQ)


def test_stdout_sink_writes_one_json_line_per_record() -> None:
    out = io.StringIO()
    StdoutSink(out).emit({"a": 1})
    assert out.getvalue() == '{"a": 1}\n'


def test_dir_sink_writes_a_file_per_run(tmp_path: Path) -> None:
    sink = DirSink(tmp_path / "t")
    sink.emit({"run_id": "r1", "n": 1})
    sink.emit({"run_id": "r1", "n": 2})
    sink.emit({"run_id": "r2", "n": 1})
    assert len((tmp_path / "t" / "r1.jsonl").read_text().splitlines()) == 2
    assert (tmp_path / "t" / "r2.jsonl").exists()


async def test_otel_makes_one_span_per_record_under_a_root_and_hides_content_by_default(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    from opentelemetry.sdk.trace import TracerProvider
    from opentelemetry.sdk.trace.export import SimpleSpanProcessor
    from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter

    from aag.adapters.trace_otel import OtelSink
    from aag.tests.conftest import PROPOSE, run_widget

    monkeypatch.delenv("AAG_TRACE_CONTENT", raising=False)
    exporter = InMemorySpanExporter()
    provider = TracerProvider()
    provider.add_span_processor(SimpleSpanProcessor(exporter))
    sink = OtelSink(provider)
    run = await run_widget([PROPOSE])
    for record in run.sink.records:
        sink.emit(record)
    spans = exporter.get_finished_spans()
    assert len(spans) == len(run.sink.records) + 1
    root = [s for s in spans if s.name == "invoke_agent widget_reset"]
    assert len(root) == 1
    assert all(
        s.parent is not None and s.parent.span_id == root[0].context.span_id
        for s in spans
        if s is not root[0]
    )
    assert all("aag.input" not in (s.attributes or {}) for s in spans)


class _NeverCalled(McpClient):
    def __init__(self) -> None:
        super().__init__("http://unused.invalid/mcp", "t")
        self.calls: list[str] = []

    async def call(self, name: str, args: dict[str, object], timeout_s: float) -> object:
        self.calls.append(name)
        return {}


@pytest.mark.parametrize("name", ["propose", "finish_task", "submit_report", "claim_task"])
async def test_tool_port_refuses_gate_tools(name: str) -> None:
    client = _NeverCalled()
    with pytest.raises(ToolError, match="gate tool"):
        await McpTools(client).call(name, {}, 1.0)
    assert client.calls == []
    await McpTools(client).call("list_interventions", {}, 1.0)
    assert client.calls == ["list_interventions"]
