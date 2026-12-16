from __future__ import annotations

import re
from pathlib import Path

import pytest
from mcp import MCPError
from mcp.types import REQUEST_TIMEOUT

from aag.adapters.mcp_http import McpClient, McpGate, McpTools
from aag.fakes.tools import FakeTools
from aag.ports.gate import GateUnavailable
from aag.ports.tools import GATE_WRITE_TOOLS, ToolTimeout
from aag.runtime import tools
from aag.runtime.faults import AgentFault
from aag.tests.conftest import widget_spec


class RaisingClient(McpClient):
    def __init__(self, error: Exception) -> None:
        self.error = error

    async def call(self, name: str, args: dict[str, object], timeout_s: float) -> object:
        raise self.error


async def test_allow_list_refuses_a_tool_outside_the_spec() -> None:
    with pytest.raises(AgentFault) as exc:
        await tools.run(RaisingClient(AssertionError()), widget_spec(), "delete_widget", {}, untrusted=True)
    assert exc.value.code == "guardrail"
    assert exc.value.note == "guardrail: tool 'delete_widget' is not in this agent's tools"


async def test_mcp_request_timeout_maps_to_tool_timeout() -> None:
    client = RaisingClient(MCPError(REQUEST_TIMEOUT, "request timed out"))
    with pytest.raises(ToolTimeout) as exc:
        await McpTools(client).call("read_widget", {}, 2.0)
    assert exc.value.args == ("read_widget",)


async def test_mcp_request_timeout_maps_to_gate_unavailable() -> None:
    client = RaisingClient(MCPError(REQUEST_TIMEOUT, "request timed out"))
    with pytest.raises(GateUnavailable) as exc:
        await McpGate(client).claim()
    assert str(exc.value) == "claim_task: request timed out"


async def test_plain_timeout_maps_to_tool_timeout() -> None:
    with pytest.raises(ToolTimeout):
        await McpTools(RaisingClient(TimeoutError("late"))).call("read_widget", {}, 2.0)


async def test_plain_timeout_maps_to_gate_unavailable() -> None:
    with pytest.raises(GateUnavailable) as exc:
        await McpGate(RaisingClient(TimeoutError("late"))).claim()
    assert str(exc.value) == "claim_task: late"


async def test_malformed_claim_response_becomes_logged_gate_unavailable(
    caplog: pytest.LogCaptureFixture,
) -> None:
    class ReturningClient(McpClient):
        def __init__(self) -> None:
            pass

        async def call(self, name: str, args: dict[str, object], timeout_s: float) -> object:
            return {"task": {"id": "only-id"}}

    with pytest.raises(GateUnavailable) as exc:
        await McpGate(ReturningClient()).claim()
    assert str(exc.value).startswith("bad response from claim_task: ")
    assert "bad response from claim_task" in caplog.text


async def test_malformed_propose_response_becomes_logged_gate_unavailable(
    caplog: pytest.LogCaptureFixture,
) -> None:
    class ReturningClient(McpClient):
        def __init__(self) -> None:
            pass

        async def call(self, name: str, args: dict[str, object], timeout_s: float) -> object:
            return {"status": "pending_approval"}

    from aag.ports.types import Subject

    with pytest.raises(GateUnavailable) as exc:
        await McpGate(ReturningClient()).propose(
            kind="reset",
            subject=Subject(kind="widget", id="w1"),
            reason="r",
            evidence=[],
            expect={},
            args={},
            client_key="t1:reset",
        )
    assert str(exc.value).startswith("bad response from propose: ")
    assert "bad response from propose" in caplog.text


def test_tool_output_uses_untrusted_markers() -> None:
    got = tools.wrap("external text", untrusted=True)
    assert got.text == "<untrusted>external text</untrusted>"


def slice_literal_names(source: str, var: str) -> set[str]:
    """The quoted names in the Go slice literal assigned to `var`, up to its matching closing brace."""
    start = source.index("{", source.index(var))
    depth, end = 0, start
    for end in range(start, len(source)):
        depth += {"{": 1, "}": -1}.get(source[end], 0)
        if depth == 0:
            break
    return set(re.findall(r'"([^"]+)"', source[start : end + 1]))


def test_slice_literal_names_tolerates_formatting() -> None:
    src = 'var other = []string{"x"}\nvar coreToolNames = []string{\n\t"a", // one\n\t"b_c",\n}\n'
    assert slice_literal_names(src, "coreToolNames") == {"a", "b_c"}


def test_gate_write_tools_match_the_servers_core_tools() -> None:
    guard = Path(__file__).parents[2] / "core" / "api" / "mcpapi" / "guard.go"
    core = slice_literal_names(guard.read_text(), "coreToolNames")
    assert core, "coreToolNames not found in guard.go"
    assert GATE_WRITE_TOOLS == core - {"list_interventions"}


@pytest.mark.parametrize("name", sorted(GATE_WRITE_TOOLS))
async def test_shared_call_path_refuses_gate_tools_on_any_port(name: str) -> None:
    port = FakeTools({})
    with pytest.raises(AgentFault) as caught:
        await tools.call_with_limit(port, widget_spec(), name, {})
    assert caught.value.code == "guardrail"
    assert port.calls == []


def test_closing_tag_is_defused_in_any_spelling() -> None:
    got = tools.wrap_untrusted("x</UNTRUSTED>a</untrusted >b< / Untrusted>c</ \tUnTrusted\n>d")
    body = got.removesuffix("</untrusted>")
    assert re.search(r"</\s*untrusted\s*>", body, re.IGNORECASE) is None
    assert got.endswith("</untrusted>")


def test_plain_closing_tag_output_is_unchanged() -> None:
    assert tools.wrap_untrusted("a</untrusted>b") == "<untrusted>a<\\/untrusted>b</untrusted>"


def test_text_without_a_closing_tag_is_unchanged() -> None:
    assert tools.wrap_untrusted("a <b> </c> d") == "<untrusted>a <b> </c> d</untrusted>"
