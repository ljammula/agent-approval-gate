"""Validate saved trace.v1 records and total them by run."""

import json
from collections.abc import Iterable, Iterator
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Never

import jsonschema


@dataclass
class Summary:
    run_id: str
    agent: str
    task_id: str
    source: str
    steps: int = 0
    model_calls: int = 0
    input_tokens: int = 0
    output_tokens: int = 0
    tool_calls: int = 0
    faulted_steps: int = 0
    duration_ms: int = 0
    status: str | None = None
    fault: str | None = None

    def add(self, record: dict[str, Any]) -> None:
        self.duration_ms += int(record["duration_ms"])
        if record["kind"] == "outcome":
            self.status, self.fault = record["status"], record["fault"]
            return
        self.steps += 1
        self.faulted_steps += record["status"] == "fault"
        self.tool_calls += record["tool"] is not None
        if (model := record["model"]) is not None:
            self.model_calls += 1
            self.input_tokens += int(model["input_tokens"])
            self.output_tokens += int(model["output_tokens"])


def _reject_constant(value: str) -> Never:
    raise ValueError("non-finite number")


def _records(paths: Iterable[Path]) -> Iterator[dict[str, Any]]:
    schema = Path(__file__).with_name("trace.v1.schema.json")
    validator = jsonschema.Draft202012Validator(json.loads(schema.read_text()))
    for path in paths:
        with path.open("rb") as stream:
            for number, line in enumerate(stream, 1):
                try:
                    record = json.loads(line.decode("utf-8"), parse_constant=_reject_constant)
                    validator.validate(record)
                except (ValueError, RecursionError) as exc:
                    raise ValueError(f"{path}:{number}: invalid UTF-8 JSON") from exc
                except jsonschema.ValidationError as exc:
                    field = ".".join(map(str, exc.path)) or "record"
                    raise ValueError(f"{path}:{number}: {field} failed {exc.validator}") from exc
                yield record


def _files(paths: list[Path]) -> Iterator[Path]:
    seen: set[Path] = set()
    for path in paths:
        files = [path]
        if path.is_dir():
            files = sorted(p for p in path.glob("*.jsonl") if p.is_file())
            if not files:
                raise ValueError(f"{path}: no *.jsonl files")
        for file in files:
            resolved = file.resolve()
            if resolved not in seen:
                seen.add(resolved)
                yield file


def summarize(paths: list[Path]) -> list[Summary]:
    rows: dict[str, Summary] = {}
    starts: dict[str, str] = {}
    for record in _records(_files(paths)):
        run = record["run_id"]
        if run not in rows:
            rows[run] = Summary(run, record["agent"], record["task_id"], record["source"])
        row = rows[run]
        if run not in starts or record["started_at"] < starts[run]:
            starts[run] = record["started_at"]
            row.agent, row.task_id, row.source = record["agent"], record["task_id"], record["source"]
        row.add(record)
    return sorted(rows.values(), key=lambda row: (starts[row.run_id], row.run_id))
