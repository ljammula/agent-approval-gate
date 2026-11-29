"""Lessons: rejected proposals become draft cases and rule lines, offline; no model text is copied."""

from __future__ import annotations

import json
import os
import shutil
from pathlib import Path

import pytest

from aag import cli, lessons
from aag.adapters.scripted import ScriptedModel
from aag.evals import case as case_mod
from aag.evals import runner
from aag.ports.types import Spec
from aag.runtime import spec as spec_mod
from aag.tests.conftest import GADGET_SPEC, ROOT

LEDGER = Path(__file__).parent / "fixtures" / "lessons-ledger.json"
GADGET_DIR = GADGET_SPEC.parent
UNIT = ROOT / "docs" / "learn" / "units" / "learning.json"
EXAMPLE = ROOT / "examples" / json.loads(UNIT.read_text())["scenario"]["example"]  # the unit names it
# The example's proposing agent: the first one whose spec has action kinds (a report agent has none).
EXAMPLE_AGENT = next(
    d for d in sorted((EXAMPLE / "agents").iterdir()) if spec_mod.load(d / "spec.yaml").kinds
)
EXAMPLE_LEDGER = EXAMPLE / "lessons" / "fixture-ledger.json"
GOLDEN = EXAMPLE / "lessons" / "golden"


def draft(ledger: Path, agent_dir: Path, out: Path) -> dict[str, str]:
    """Run the CLI and return every output file by its path under `out`."""
    code = cli.main(["lessons", "--ledger", str(ledger), "--agent-dir", str(agent_dir), "--out", str(out)])
    assert code == 0
    return {p.relative_to(out).as_posix(): p.read_text() for p in sorted(out.rglob("*")) if p.is_file()}


def test_output_is_byte_identical_across_runs_and_input_sequence(tmp_path: Path) -> None:
    rows = json.loads(LEDGER.read_text())
    reversed_ledger = tmp_path / "reversed.json"
    reversed_ledger.write_text(json.dumps(list(reversed(rows)), indent=7))
    first = draft(LEDGER, GADGET_DIR, tmp_path / "a")
    again = draft(LEDGER, GADGET_DIR, tmp_path / "b")
    shuffled = draft(reversed_ledger, GADGET_DIR, tmp_path / "c")
    assert first == again == shuffled
    assert sorted(first) == [
        "REVIEW.md",
        "cases/lesson-restart-bb22cc33.yaml.draft",
        "cases/lesson-unjam-aa11bb22.yaml.draft",
        "playbook.draft.md",
    ]
    assert (
        first["playbook.draft.md"].splitlines()[0].startswith("L-aa11bb22: when load=7, do not propose unjam")
    )


def test_the_playbook_holds_one_rule_line_per_rejection(tmp_path: Path) -> None:
    out = draft(LEDGER, GADGET_DIR, tmp_path)
    assert out["playbook.draft.md"].splitlines() == [
        "L-aa11bb22: when load=7, do not propose unjam; escalate",
        "L-bb22cc33: when load=9, do not propose restart; escalate",
    ]


def test_note_never_reaches_the_rule_line(tmp_path: Path) -> None:
    out = draft(LEDGER, GADGET_DIR, tmp_path)
    assert "L-FORGED00" not in out["playbook.draft.md"]
    assert "too soon" not in out["playbook.draft.md"]
    review = out["REVIEW.md"].splitlines()
    notes = [line for line in review if "note: " in line and line.strip().startswith("- `note:")]
    assert len(notes) == 2
    assert "L-FORGED00" in notes[1]  # quoted, on the one note line
    assert "\u202e" not in out["REVIEW.md"]


def test_a_note_is_capped_and_loses_control_characters() -> None:
    cleaned = lessons._clean_note("a\x00b\x1b[31m\r\nc" + "x" * 500)
    assert "\n" not in cleaned and "\x00" not in cleaned and "\x1b" not in cleaned
    assert len(cleaned) == lessons.NOTE_CAP


def agent_copy(tmp_path: Path) -> Path:
    agent = tmp_path / "agent"
    shutil.copytree(GADGET_DIR, agent)
    return agent


def test_out_dir_under_evals_is_refused(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    agent = agent_copy(tmp_path)
    for name in ("evals", "playbooks"):
        out = agent / name / "drafts"
        args = ["lessons", "--ledger", str(LEDGER), "--agent-dir", str(agent), "--out", str(out)]
        assert cli.main(args) == 2
        assert not out.exists()
    assert "drafts never go where a run reads them" in capsys.readouterr().err


def test_out_dir_reached_through_a_symlink_is_refused(tmp_path: Path) -> None:
    agent = agent_copy(tmp_path)
    (agent / "evals").mkdir()
    link = tmp_path / "innocent"
    os.symlink(agent / "evals", link)
    with pytest.raises(ValueError, match="inside the agent's evals"):
        lessons.check_out(link / "drafts", agent)


def test_an_out_dir_named_evals_outside_the_agent_is_allowed(tmp_path: Path) -> None:
    out = tmp_path / "x" / "evals" / "run"
    assert "playbook.draft.md" in draft(LEDGER, GADGET_DIR, out)


def test_model_reason_and_evidence_are_never_copied(tmp_path: Path) -> None:
    out = draft(LEDGER, GADGET_DIR, tmp_path)
    for text in out.values():
        assert "CANARY" not in text


def test_uncoded_arg_value_renders_not_coded(tmp_path: Path) -> None:
    review = draft(LEDGER, GADGET_DIR, tmp_path)["REVIEW.md"]
    assert "args delay=5, label=<not coded>" in review
    assert "has spaces" not in review and "<b>" not in review


def test_two_owned_kinds_write_a_placeholder_that_fails_require_owned(tmp_path: Path) -> None:
    spec = spec_mod.load(EXAMPLE_AGENT / "spec.yaml")
    assert len(spec.owns) > 1
    out = draft(EXAMPLE_LEDGER, EXAMPLE_AGENT, tmp_path)
    case = next(v for k, v in out.items() if k.startswith("cases/"))
    assert f"kind: {lessons.KIND_PLACEHOLDER}" in case
    assert lessons.KIND_PLACEHOLDER not in spec.owns


def test_only_rejected_rows_are_drafted(tmp_path: Path) -> None:
    out = draft(LEDGER, GADGET_DIR, tmp_path)
    assert not any("cc33dd44" in name for name in out)


def test_a_ledger_that_is_not_an_array_is_refused(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    bad = tmp_path / "bad.json"
    bad.write_text('{"interventions": []}')
    args = ["lessons", "--ledger", str(bad), "--agent-dir", str(GADGET_DIR), "--out", str(tmp_path / "o")]
    assert cli.main(args) == 2
    assert "JSON array" in capsys.readouterr().err


def accept(
    agent_dir: Path, out: Path, work: Path, task_kind: str | None = None
) -> tuple[Spec, list[case_mod.Case]]:
    """What a person does: copy the agent, add the rule lines to the owned playbook, drop `.draft`."""
    agent = work / "agent"
    shutil.copytree(agent_dir, agent)
    spec = spec_mod.load(agent / "spec.yaml")
    kind = task_kind or spec.owns[0]
    playbook = agent / spec.playbooks[kind]
    playbook.write_text(playbook.read_text() + "\n" + (out / lessons.PLAYBOOK_FILE).read_text())
    evals = agent / "evals"
    evals.mkdir(exist_ok=True)
    for path in sorted((out / lessons.CASE_DIR).glob("*.yaml.draft")):
        text = path.read_text().replace(lessons.KIND_PLACEHOLDER, kind)
        (evals / path.name.removesuffix(".draft")).write_text(text)
    return spec_mod.load(agent / "spec.yaml"), case_mod.load_dir(evals)


async def test_the_draft_case_loads_and_passes_once_a_person_accepts_it(tmp_path: Path) -> None:
    out = tmp_path / "drafts"
    draft(LEDGER, GADGET_DIR, out)
    spec, loaded = accept(GADGET_DIR, out, tmp_path)
    assert [c.name for c in loaded] == ["lesson-restart-bb22cc33", "lesson-unjam-aa11bb22"]
    summary = await runner.run(spec, loaded, ScriptedModel)
    assert summary.passed, summary.lines


async def test_the_case_fails_when_the_rule_line_is_not_in_the_playbook(tmp_path: Path) -> None:
    out = tmp_path / "drafts"
    draft(LEDGER, GADGET_DIR, out)
    spec, loaded = accept(GADGET_DIR, out, tmp_path)
    bare = spec.model_copy(update={"playbook_text": {"jam": "If the load is high, propose `unjam`."}})
    summary = await runner.run(bare, loaded, ScriptedModel)
    assert not summary.passed


def test_the_example_fixture_matches_the_golden(tmp_path: Path) -> None:
    out = draft(EXAMPLE_LEDGER, EXAMPLE_AGENT, tmp_path)
    golden = {
        p.relative_to(GOLDEN).as_posix(): p.read_text() for p in sorted(GOLDEN.rglob("*")) if p.is_file()
    }
    assert out == golden


def test_the_lessons_unit_names_this_module_and_its_walk() -> None:
    unit = json.loads(UNIT.read_text())
    assert unit["code"]["file"] == "aag/lessons.py"
    assert unit["eval"]["walk"] == "make lessons-walk"
    assert unit["eval"]["file"] == "aag/tests/test_lessons.py"
