"""Behaviour 14 and the trace.v1 format: every record validates, is capped, and is numbered."""

from __future__ import annotations

import json
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

import jsonschema
import pytest

from aag.adapters.scripted import ScriptedModel
from aag.evals import case as case_mod
from aag.evals import runner
from aag.fakes.clock import FakeClock
from aag.fakes.trace import MemorySink
from aag.runtime.trace import CAP, Tracer, stamp, uuid7
from aag.tests.conftest import PROPOSE, ROOT, run_widget, widget_spec

SCHEMA = json.loads((Path(__file__).resolve().parents[1] / "trace.v1.schema.json").read_text())
CHECKER = jsonschema.Draft202012Validator(SCHEMA)


def assert_valid(records: list[dict[str, Any]]) -> None:
    for record in records:
        errors = sorted(CHECKER.iter_errors(record), key=str)
        assert not errors, f"{record['name']}: {errors[0].message}"
    assert [r["n"] for r in records] == list(range(1, len(records) + 1))
    assert records[-1]["kind"] == "outcome" and all(r["kind"] == "step" for r in records[:-1])


async def test_every_record_of_a_happy_run_is_schema_valid() -> None:
    run = await run_widget([PROPOSE])
    assert_valid(run.sink.records)


@pytest.mark.parametrize(
    "answers,tools,gate",
    [
        (["nope"], None, {}),
        ([], {"get_widget": {"fault": "timeout"}}, {}),
        ([PROPOSE], None, {"finish_failures": 9}),
        ([PROPOSE], None, {"deny_propose": "no"}),
    ],
)
async def test_records_of_faulty_runs_are_schema_valid(
    answers: list[Any], tools: Any, gate: dict[str, Any]
) -> None:
    run = await run_widget(answers, tools, **gate)
    assert_valid(run.sink.records)


async def test_the_minimal_agent_eval_cases_emit_valid_records() -> None:
    cases = case_mod.load_dir(ROOT / "examples" / "minimal" / "agents" / "widget_reset" / "evals")
    rigs = runner.build(cases, ScriptedModel)
    await runner.work(widget_spec(), rigs)
    assert len(rigs) == 6
    for rig in rigs:
        assert_valid(rig.sink.records)


def test_a_record_that_breaks_the_schema_is_caught() -> None:
    bad = {"v": "trace.v1", "kind": "step"}
    assert list(CHECKER.iter_errors(bad))


def test_input_and_output_are_capped() -> None:
    sink = MemorySink()
    clock = FakeClock()
    tracer = Tracer(
        sink, clock, task_id="t", agent="a", spec="a@1", source="scripted", rand=lambda n: bytes(n)
    )
    tracer.step(
        pattern="worker",
        actor="code",
        name="x",
        mark="",
        input="i" * 5000,
        output="o" * 5000,
        started_at=clock.now(),
    )
    rec = sink.records[0]
    assert len(rec["input"]) == CAP and len(rec["output"]) == CAP


def test_uuid7_is_version_7_and_time_ordered() -> None:
    a = uuid7(datetime(2026, 11, 26, 10, 0, 0, tzinfo=UTC), bytes(10))
    b = uuid7(datetime(2026, 11, 26, 10, 0, 1, tzinfo=UTC), bytes(10))
    assert a[14] == "7" and a < b


def test_stamp_format() -> None:
    assert stamp(datetime(2026, 11, 26, 10, 0, 0, 5000, tzinfo=UTC)) == "2026-11-26T10:00:00.005Z"
