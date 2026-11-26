"""The trace port: where trace.v1 records go."""

from __future__ import annotations

from typing import Any, Protocol


class TraceSink(Protocol):
    def emit(self, record: dict[str, Any]) -> None: ...
