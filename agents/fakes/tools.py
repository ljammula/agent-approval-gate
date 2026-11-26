"""A tool port with canned results. A tool maps to {"result": ...} or {"fault": "timeout"|"error"}."""

from __future__ import annotations

from typing import Any

from agents.ports.tools import ToolError, ToolTimeout


class FakeTools:
    def __init__(self, tools: dict[str, dict[str, Any]] | None = None) -> None:
        self.tools = tools or {}
        self.calls: list[tuple[str, dict[str, Any], float]] = []

    async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any:
        self.calls.append((name, args, timeout_s))
        spec = self.tools.get(name)
        if spec is None:
            raise ToolError(f"no such tool {name}")
        fault = spec.get("fault")
        if fault == "timeout":
            raise ToolTimeout(name)
        if fault:
            raise ToolError(f"{name} failed")
        return spec.get("result")
