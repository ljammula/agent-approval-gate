"""Walk one pattern: run its case twice, without the pattern and with it, and print every trace record.

    python -m aag walk --unit docs/learn/units/<id>.json [--live] [--json] [--write]

Flow:

    1. load     the unit names the pattern (`id`) and its eval case (`eval.file`); the agent
                directory is the case's own, so this module names no example
    2. run      the case goes through the eval runner twice: the spec with the pattern switched off
                and the case's `without` entry, then the spec and case as they are
    3. print    one line per record: `n actor name mark | input -> output (note)`, the pattern's own
                steps starred, a verdict line after each side; `--json` prints trace.v1 JSONL instead
    4. write    with `--write`, the unit's `traces` are replaced by this run (source "scripted")

Exit 1 when either side does not meet the case's expectation. `--live` swaps the scripted model for the
CLI model AAG_MODEL names (default claude-cli) and the fake clock for the wall clock; the tools stay
canned.
"""

from __future__ import annotations

import json
import os
import re
from dataclasses import dataclass
from datetime import timedelta
from pathlib import Path
from typing import Any

from aag.adapters import recording
from aag.adapters.clock import SystemClock
from aag.adapters.scripted import ScriptedModel
from aag.evals import case as case_mod
from aag.evals import runner
from aag.fakes.clock import FakeClock
from aag.ports.types import Spec
from aag.runtime import patterns
from aag.runtime import spec as spec_mod

LINE_CAP = 150
KEPT_PATTERNS = ("tool_use",)  # the reads that lead into a pattern's own steps
KEPT_NAMES = ("decide", "act")
# A pattern whose steps only make sense beside another's: the planning walk keeps the loop's records,
# which show the reads made (and the one refused) when the plan check is off.
COMPANIONS = {"planning": ("agent_loop",)}
DECIDE_TAIL = 140


@dataclass(frozen=True)
class Unit:
    id: str
    file: Path
    case: Path
    doc: dict[str, Any]


@dataclass(frozen=True)
class Side:
    name: str  # "without" or "with"
    records: list[dict[str, Any]]
    mismatches: list[str]
    outcome: str
    prompt: str = ""  # the decide request's whole prompt; the record's copy is capped


def load_unit(path: Path) -> Unit:
    """The unit file, and the eval case it names (a path from the repository root)."""
    try:
        doc = json.loads(path.read_text())
        pattern_id, case_file, flow = doc["id"], doc["eval"]["file"], doc["flow"]
    except (OSError, ValueError, KeyError, TypeError) as exc:
        raise ValueError(f"walk: {path}: not a unit with an id, a flow and an eval.file ({exc})") from exc
    if not isinstance(flow, list) or not all(isinstance(line, str) for line in flow):
        raise ValueError(f"walk: {path}: flow must be a list of lines")
    patterns.known(pattern_id)
    root = repo_root(path)
    case = root / case_file
    if not case.is_file():
        raise ValueError(f"walk: {path}: eval.file {case_file} does not exist")
    return Unit(pattern_id, path, case, doc)


def repo_root(path: Path) -> Path:
    """The nearest ancestor of the unit file that holds docs/learn."""
    for parent in path.resolve().parents:
        if (parent / "docs" / "learn").is_dir():
            return parent
    raise ValueError(f"walk: {path}: no ancestor directory holds docs/learn")


async def run(unit_file: Path, *, live: bool, as_json: bool, write: bool) -> int:
    if write and live:
        raise ValueError("walk: --write records scripted traces; drop --live")
    unit = load_unit(unit_file)
    sides = await walk(unit, live=live)
    if as_json:
        print("\n".join(json.dumps(r, sort_keys=True) for side in sides for r in side.records))
    else:
        print("\n".join(lines(unit, sides)))
    passed = all(not side.mismatches for side in sides)
    if write and passed:
        unit.file.write_text(dump(with_traces(unit, sides)))
    return 0 if passed else 1


async def walk(unit: Unit, *, live: bool = False) -> list[Side]:
    """The case without the pattern, then with it."""
    agent_dir = unit.case.parent.parent
    spec = spec_mod.load(agent_dir / "spec.yaml")
    case = case_mod.load(unit.case)
    off = patterns.without(spec, unit.id)
    return [
        await run_side("without", off, case.ablated(unit.id), 0, live),
        await run_side("with", spec, case, 1, live),
    ]


async def run_side(name: str, spec: Spec, case: case_mod.Case, second: int, live: bool) -> Side:
    if live:
        model, _probe = recording.live_model(os.environ.get("AAG_MODEL") or "claude-cli")
        rigs = runner.build([case], lambda _script: model, make_clock=SystemClock, source="live")
    else:  # the second side starts a second later, so the two runs do not share a run id
        rigs = runner.build(
            [case], ScriptedModel, make_clock=lambda: FakeClock(runner.START + timedelta(seconds=second))
        )
    await runner.work(spec, rigs)
    rig = rigs[0]
    prompt = next((r.prompt for r in rig.asked.requests if r.step == "decide"), "")
    return Side(name, rig.sink.records, runner.mismatches(rig), outcome_of(rig), prompt)


def outcome_of(rig: runner.Rig) -> str:
    if rig.result is None:
        return "crashed"
    sent = len(rig.gate.proposals)
    return f"{rig.result.outcome}, {sent} proposal{'' if sent == 1 else 's'} sent"


def one_line(text: str, cap: int = LINE_CAP) -> str:
    flat = re.sub(r"\s+", " ", text).strip()
    return flat if len(flat) <= cap else flat[: cap - 1] + "…"


def shown_input(record: dict[str, Any], prompt: str) -> str:
    """The record's input; for the decide step, whose input is the whole prompt, its size and its end,
    which is where a pattern's addition to the prompt lands. The record's copy is capped at 2000
    characters, so the size and end come from the request the model was given."""
    if record["name"] != "decide" or not prompt:
        return one_line(record["input"])
    return f"prompt of {len(prompt)} characters, ending: {one_line(prompt[-DECIDE_TAIL:])}"


def lines(unit: Unit, sides: list[Side]) -> list[str]:
    out: list[str] = [f"walk {unit.id}: {unit.case.name}"]
    for side in sides:
        out.append(f"-- {side.name} {unit.id}")
        out += [line(unit, r, side.prompt) for r in side.records]
        verdict = "ok" if not side.mismatches else "FAIL " + "; ".join(side.mismatches)
        out.append(f"{side.name}: {verdict} ({side.outcome})")
    return out


def line(unit: Unit, record: dict[str, Any], prompt: str) -> str:
    star = "*" if record["pattern"] == unit.id else " "
    note = f" ({one_line(record['note'])})" if record["note"] else ""
    who = " ".join(part for part in (record["name"], record["mark"]) if part)
    return (
        f"{star}{record['n']:>2} {record['actor']:<5} {who} | "
        f"{shown_input(record, prompt)} -> {one_line(record['output'])}{note}"
    )


def flow_marks(unit: Unit) -> set[str]:
    """The marks that appear exactly once in the unit's flow lines: the only ones a step may keep."""
    tokens = re.findall(r"\[[^\]]*\]", " ".join(unit.doc["flow"]))
    return {t for t in tokens if tokens.count(t) == 1}


def kept(unit: Unit, record: dict[str, Any]) -> bool:
    shown = (unit.id, *KEPT_PATTERNS, *COMPANIONS.get(unit.id, ()))
    own = record["pattern"] in shown
    return bool(record["kind"] == "step" and (own or record["name"] in KEPT_NAMES))


def side_trace(unit: Unit, side: Side) -> dict[str, Any]:
    marks = flow_marks(unit)
    steps = []
    for n, record in enumerate((r for r in side.records if kept(unit, r)), start=1):
        step: dict[str, Any] = {"n": n, "actor": record["actor"], "name": record["name"]}
        if record["mark"] in marks:
            step["mark"] = record["mark"]
        step.update(
            input=shown_input(record, side.prompt),
            output=one_line(record["output"]),
            note=one_line(record["note"]),
        )
        steps.append(step)
    return {"source": "scripted", "steps": steps, "outcome": side.outcome}


def with_traces(unit: Unit, sides: list[Side]) -> dict[str, Any]:
    """The unit with `traces` from this run, placed after `eval` when the unit has none yet."""
    traces = {side.name: side_trace(unit, side) for side in sides}
    doc = dict(unit.doc)
    if "traces" in doc:
        doc["traces"] = traces
        return doc
    out: dict[str, Any] = {}
    for key, value in doc.items():
        out[key] = value
        if key == "eval":
            out["traces"] = traces
    return out


def dump(doc: dict[str, Any]) -> str:
    return json.dumps(doc, indent=2, ensure_ascii=False) + "\n"
