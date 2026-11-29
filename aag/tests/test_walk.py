"""`aag walk`: one pattern's case, without and with it, as printed lines and as the unit's recorded traces."""

from __future__ import annotations

import json
import shutil
from pathlib import Path

import pytest
import yaml

from aag import walk
from aag.tests.conftest import ROOT
from aag.tests.test_evals import REJECTED_BEFORE

UNITS = ROOT / "docs" / "learn" / "units"
WIDGET = ROOT / "examples" / "minimal" / "agents" / "widget_reset"
WALKED = ["parallelization", "memory"]


@pytest.mark.parametrize("pattern_id", WALKED)
async def test_committed_unit_traces_match_the_walk(pattern_id: str) -> None:
    unit = walk.load_unit(UNITS / f"{pattern_id}.json")
    sides = await walk.walk(unit)
    assert [s.mismatches for s in sides] == [[], []]
    committed = unit.doc["traces"]
    assert committed == walk.with_traces(unit, sides)["traces"], (
        f"{pattern_id}: traces are stale; run: make walk-record P={pattern_id}"
    )
    assert {committed["without"]["source"], committed["with"]["source"]} == {"scripted"}


@pytest.mark.parametrize("pattern_id", WALKED)
async def test_the_pattern_steps_are_starred_and_only_in_the_with_side(
    pattern_id: str, capsys: pytest.CaptureFixture[str]
) -> None:
    assert await walk.run(UNITS / f"{pattern_id}.json", live=False, as_json=False, write=False) == 0
    out = capsys.readouterr().out.splitlines()
    split = out.index(f"-- with {pattern_id}")
    assert not any(line.startswith("*") for line in out[:split])
    assert any(line.startswith("*") for line in out[split:])
    assert out[split - 1].startswith("without: ok") and out[-1].startswith("with: ok")


async def test_json_prints_trace_v1_records_with_two_distinct_runs(
    capsys: pytest.CaptureFixture[str],
) -> None:
    await walk.run(UNITS / "memory.json", live=False, as_json=True, write=False)
    records = [json.loads(line) for line in capsys.readouterr().out.splitlines()]
    assert {r["v"] for r in records} == {"trace.v1"}
    assert len({r["run_id"] for r in records}) == 2


async def test_a_side_that_misses_the_expectation_exits_1_and_writes_nothing(tmp_path: Path) -> None:
    agent = tmp_path / "agents" / "a"
    shutil.copytree(WIDGET, agent)
    spec = agent / "spec.yaml"
    spec.write_text(spec.read_text() + "memory: ledger\n")
    wrong = {**REJECTED_BEFORE, "expect": {**REJECTED_BEFORE["expect"], "outcome": "waited"}}
    (agent / "evals" / "wrong.yaml").write_text(yaml.safe_dump(wrong))
    unit_file = tmp_path / "docs" / "learn" / "units" / "memory.json"
    unit_file.parent.mkdir(parents=True)
    doc = json.loads((UNITS / "memory.json").read_text())
    doc["eval"]["file"] = "agents/a/evals/wrong.yaml"
    unit_file.write_text(json.dumps(doc))
    before = unit_file.read_text()
    assert await walk.run(unit_file, live=False, as_json=False, write=True) == 1
    assert unit_file.read_text() == before


async def test_write_refuses_a_live_run() -> None:
    with pytest.raises(ValueError, match="--write records scripted traces"):
        await walk.run(UNITS / "memory.json", live=True, as_json=False, write=True)
