"""The small adapters: scripted file, JSONL sinks, MCP result decoding, OTel spans."""

from __future__ import annotations

import io
import json
from pathlib import Path
from typing import Any

import pytest
from mcp import MCPError
from mcp.types import INTERNAL_ERROR, CallToolResult, TextContent

from aag.adapters.mcp_http import McpClient, McpGate, McpTools, ToolRefused, result_value
from aag.adapters.scripted import ScriptedModel
from aag.adapters.trace_jsonl import DirSink, StdoutSink
from aag.fakes.clock import FakeClock
from aag.ports.gate import GateDenied, GateUnavailable
from aag.ports.model import ModelError, ModelRequest
from aag.ports.tools import ToolError
from aag.ports.types import Intervention, Report, Subject, Task
from aag.runtime import recover
from aag.tests.conftest import ROOT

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


class FakeMcpClient(McpClient):
    """Answers every call with a reply, or raises an error; records what it was asked."""

    def __init__(self, reply: object = None, error: Exception | None = None) -> None:
        self.reply, self.error = reply, error
        self.calls: list[tuple[str, dict[str, object], float]] = []

    async def call(self, name: str, args: dict[str, object], timeout_s: float) -> object:
        self.calls.append((name, args, timeout_s))
        if self.error is not None:
            raise self.error
        return self.reply


TASK = {
    "id": "t1",
    "kind": "check",
    "subject": {"kind": "widget", "id": "w1"},
    "claimed_at": "2026-01-01T00:00:00Z",
}


async def test_mcp_gate_claim_returns_the_task() -> None:
    client = FakeMcpClient({"task": TASK})

    task = await McpGate(client, timeout_s=7.0).claim()

    assert isinstance(task, Task) and task.id == "t1" and task.subject.id == "w1"
    assert client.calls == [("claim_task", {}, 7.0)]


async def test_mcp_gate_claim_with_no_task_returns_none() -> None:
    assert await McpGate(FakeMcpClient({"task": None})).claim() is None


@pytest.mark.parametrize("reply", ["oops", {}, {"task": {"id": "t1"}}])
async def test_mcp_gate_claim_with_a_malformed_reply_is_unavailable(
    reply: object, caplog: pytest.LogCaptureFixture
) -> None:
    with caplog.at_level("WARNING", logger="aag.mcp"):
        with pytest.raises(GateUnavailable, match="^bad response from claim_task"):
            await McpGate(FakeMcpClient(reply)).claim()

    assert "bad response from claim_task" in caplog.text


async def test_mcp_gate_finish_sends_the_outcome() -> None:
    client = FakeMcpClient({})

    await McpGate(client, timeout_s=7.0).finish("t1", "done", "all good")

    assert client.calls == [("finish_task", {"task_id": "t1", "outcome": "done", "note": "all good"}, 7.0)]


async def test_mcp_gate_submit_report_sends_its_args_and_returns_the_report() -> None:
    client = FakeMcpClient({"id": "r1"})

    report = await McpGate(client).submit_report(task_id="t1", title="T", body="B", evidence=["e1"])

    assert isinstance(report, Report) and report.id == "r1"
    assert client.calls[0][:2] == (
        "submit_report",
        {"task_id": "t1", "title": "T", "body": "B", "evidence": ["e1"]},
    )


async def test_mcp_gate_submit_report_with_a_malformed_reply_is_unavailable() -> None:
    with pytest.raises(GateUnavailable, match="^bad response from submit_report"):
        await McpGate(FakeMcpClient({})).submit_report(task_id="t1", title="T", body="B", evidence=[])


async def test_mcp_gate_maps_a_refused_call_to_denied() -> None:
    with pytest.raises(GateDenied, match="^nope$"):
        await McpGate(FakeMcpClient(error=ToolRefused("nope"))).claim()


async def test_mcp_gate_maps_a_timeout_to_unavailable() -> None:
    with pytest.raises(GateUnavailable, match="^claim_task: slow$"):
        await McpGate(FakeMcpClient(error=TimeoutError("slow"))).claim()


async def test_mcp_gate_maps_an_mcp_error_to_unavailable() -> None:
    with pytest.raises(GateUnavailable, match="^claim_task: server broke$"):
        await McpGate(FakeMcpClient(error=MCPError(INTERNAL_ERROR, "server broke"))).claim()


async def test_mcp_gate_maps_a_transport_failure_to_unavailable() -> None:
    with pytest.raises(GateUnavailable, match="^claim_task: OSError: boom$"):
        await McpGate(FakeMcpClient(error=OSError("boom"))).claim()


# The wire form of a tool error, shared with the Go server's tests (core/api/mcpapi/errors_test.go).
WIRE_CASES = json.loads((ROOT / "core" / "api" / "mcpapi" / "testdata" / "tool_errors.json").read_text())


@pytest.mark.parametrize("case", WIRE_CASES, ids=[c["name"] for c in WIRE_CASES])
async def test_a_wire_error_maps_to_the_kind_the_server_gave_it(case: dict[str, Any]) -> None:
    res = CallToolResult.model_validate(case["result"])
    expected = {"refusal": GateDenied, "failure": GateUnavailable}[case["kind"]]
    with pytest.raises(expected) as caught:
        await McpGate(ReplayClient([res])).finish("t1", "done", "n")
    if case["kind"] == "failure":
        assert "internal" not in str(caught.value)  # the server's text never reaches the caller


class ReplayClient(McpClient):
    """Answers each call with the next queued tool result, as McpClient.call would read it."""

    def __init__(self, results: list[CallToolResult]) -> None:
        self.results = list(results)
        self.calls: list[str] = []

    async def call(self, name: str, args: dict[str, object], timeout_s: float) -> object:
        self.calls.append(name)
        return result_value(self.results.pop(0))


def wire_result(kind: str) -> CallToolResult:
    return CallToolResult.model_validate(next(c["result"] for c in WIRE_CASES if c["name"] == kind))


OK = CallToolResult(content=[TextContent(type="text", text="{}")])


async def test_finish_is_retried_after_one_wire_failure_and_not_after_a_refusal() -> None:
    client = ReplayClient([wire_result("failure"), OK])
    done = await recover.finish(McpGate(client), FakeClock(), "t1", "proposed", "n")
    assert (done.done, done.attempts, client.calls) == (True, 2, ["finish_task", "finish_task"])
    for name in ("refusal", "refusal whose text says internal"):
        client = ReplayClient([wire_result(name), OK])
        done = await recover.finish(McpGate(client), FakeClock(), "t1", "proposed", "n")
        assert (done.done, done.attempts) == (False, 1)


async def test_submit_report_is_not_retried_after_a_wire_failure() -> None:
    client = ReplayClient([wire_result("failure"), OK])
    with pytest.raises(GateUnavailable):
        await McpGate(client).submit_report(task_id="t1", title="T", body="B", evidence=[])
    assert client.calls == ["submit_report"]
