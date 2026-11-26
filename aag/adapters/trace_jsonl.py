"""Trace records as JSON lines: to stdout (logs go to stderr) or to <dir>/<run_id>.jsonl."""

from __future__ import annotations

import json
import sys
from pathlib import Path
from typing import Any, TextIO


class StdoutSink:
    def __init__(self, stream: TextIO | None = None) -> None:
        self._stream = stream or sys.stdout

    def emit(self, record: dict[str, Any]) -> None:
        self._stream.write(json.dumps(record) + "\n")
        self._stream.flush()


class DirSink:
    def __init__(self, directory: Path) -> None:
        directory.mkdir(parents=True, exist_ok=True)
        self._dir = directory

    def emit(self, record: dict[str, Any]) -> None:
        with (self._dir / f"{record['run_id']}.jsonl").open("a") as f:
            f.write(json.dumps(record) + "\n")
