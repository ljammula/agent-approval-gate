"""The tool port: read tools an agent may call, each with its own time limit."""

from __future__ import annotations

from typing import Any, Protocol


class ToolError(Exception):
    """The tool ran and reported an error."""


class ToolTimeout(Exception):
    """The tool did not answer within its time limit."""


class ToolPort(Protocol):
    async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any: ...
