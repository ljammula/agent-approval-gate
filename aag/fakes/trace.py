"""A trace sink that keeps the records in a list."""

from __future__ import annotations

from typing import Any


class MemorySink:
    def __init__(self) -> None:
        self.records: list[dict[str, Any]] = []

    def emit(self, record: dict[str, Any]) -> None:
        self.records.append(record)
