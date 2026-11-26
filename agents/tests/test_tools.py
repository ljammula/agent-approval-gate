from __future__ import annotations

import pytest
from mcp import MCPError
from mcp.types import REQUEST_TIMEOUT

from agents.adapters.mcp_http import McpClient, McpGate, McpTools
from agents.ports.gate import GateUnavailable
from agents.ports.tools import ToolTimeout
from agents.runtime import tools
from agents.runtime.faults import AgentFault
from agents.tests.conftest import widget_spec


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

    from agents.ports.types import Subject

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
