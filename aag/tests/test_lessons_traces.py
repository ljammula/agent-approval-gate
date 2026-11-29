"""The learning unit's recorded traces are the lessons run on the example's fixture ledger, and stay current.

Rewrite them with `AAG_UPDATE_TRACES=1 uv run pytest aag/tests/test_lessons_traces.py`.
"""

from __future__ import annotations

import json
import os
from pathlib import Path
from typing import Any

from aag import lessons
from aag.adapters.scripted import ScriptedModel
from aag.evals import runner
from aag.runtime import spec as spec_mod
from aag.tests.test_lessons import EXAMPLE_AGENT, EXAMPLE_LEDGER, UNIT, accept, draft


def step(n: int, actor: str, name: str, mark: str, text_in: str, text_out: str) -> dict[str, Any]:
    record: dict[str, Any] = {"n": n, "actor": actor, "name": name}
    if mark:
        record["mark"] = mark
    return {**record, "input": text_in, "output": text_out, "note": ""}


async def walk_traces(work: Path) -> dict[str, Any]:
    """Two traces, recorded from a run: no lessons, then lessons and a person's commit."""
    ledger = json.loads(EXAMPLE_LEDGER.read_text())
    out = work / "drafts"
    files = draft(EXAMPLE_LEDGER, EXAMPLE_AGENT, out)
    rejected = lessons.select(ledger)
    first, rule = rejected[0], files["playbook.draft.md"].splitlines()[0]
    spec = spec_mod.load(EXAMPLE_AGENT / "spec.yaml")
    task_kind = sorted(spec.owns)[-1]
    bare = sum(line.startswith("L-") for line in spec.playbook_text[task_kind].splitlines())
    reject = step(
        1, "gate", "reject", "", f"reject {first.kind} on {first.subject_id}", "rejected, kept in the ledger"
    )
    accepted, loaded = accept(EXAMPLE_AGENT, out, work, task_kind)
    summary = await runner.run(accepted, loaded, ScriptedModel)
    assert summary.passed, summary.lines
    case_file = f"cases/{lessons.case_name(first)}.yaml.draft"
    reads = ", ".join(sorted(spec.expect))
    cases = len(summary.verdicts)
    lid = f"L-{first.id8}"
    ledger_in = f"ledger of {len(ledger)} interventions"
    select_out = f"{len(rejected)} rejected, sorted by created_at"
    case_out = f"{case_file}: reads at {reads}; the script escalates"
    write_out = f"{len(files)} files, none under evals/ or playbooks/"
    commit_in = f"add the rules to the {task_kind} playbook, name the task kind, drop .draft"
    read_out = f"{bare} rule lines with an id; the same proposal is possible again"
    without = [reject, step(2, "code", "read playbook", "", f"the {task_kind} playbook", read_out)]
    with_lessons = [
        reject,
        step(2, "code", "select", "[1 select]", ledger_in, select_out),
        step(3, "code", "draft case", "[2 draft case]", lid, case_out),
        step(4, "code", "draft rule", "[3 draft rule]", lid, rule),
        step(5, "code", "write", "[4 write drafts]", "--out <dir>", write_out),
        step(6, "person", "commit", "[5 person commits]", commit_in, f"eval: {cases} of {cases} cases pass"),
    ]  # fmt: skip
    return {
        "without": {
            "source": "recorded",
            "steps": without,
            "outcome": "nothing changed: the agent has no record that a person said no",
        },
        "with": {
            "source": "recorded",
            "steps": with_lessons,
            "outcome": f"{len(rejected)} drafts wait for review; the agent changes only on a person's commit",
        },
    }


async def test_the_units_recorded_traces_are_current(tmp_path: Path) -> None:
    got = await walk_traces(tmp_path)
    unit = json.loads(UNIT.read_text())
    if os.environ.get("AAG_UPDATE_TRACES"):
        unit["traces"] = got
        UNIT.write_text(json.dumps(unit, indent=2) + "\n")
        return
    assert unit.get("traces") == got, "stale: rerun with AAG_UPDATE_TRACES=1 (see this file's docstring)"
