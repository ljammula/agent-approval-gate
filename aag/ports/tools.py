"""The tool port: read tools an agent may call, each with its own time limit."""

from __future__ import annotations

from typing import Any, Protocol

# The core tools that act on the gate. They go through the gate port, never the tool port.
# `list_interventions` is a read (the memory pattern calls it), so it is not here.
# aag/tests/test_tools.py checks this list against core/api/mcpapi/guard.go.
GATE_WRITE_TOOLS = frozenset({"claim_task", "finish_task", "propose", "submit_report"})


class ToolError(Exception):
    """The tool ran and reported an error."""


class ToolTimeout(Exception):
    """The tool did not answer within its time limit."""


class ToolPort(Protocol):
    async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any: ...
