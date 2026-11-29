"""Behaviour 1: a spec that cannot work is refused, naming the field."""

from __future__ import annotations

from pathlib import Path

import pytest
import yaml

from aag.runtime import spec as spec_mod
from aag.runtime.prompt import system
from aag.tests.conftest import GADGET_SPEC, WIDGET_SPEC


def broken(tmp_path: Path, **changes: object) -> Path:
    raw = yaml.safe_load(WIDGET_SPEC.read_text())
    raw.update(changes)
    (tmp_path / "playbooks").mkdir(exist_ok=True)
    (tmp_path / "playbooks" / "stuck.md").write_text("play")
    path = tmp_path / "spec.yaml"
    path.write_text(yaml.safe_dump(raw))
    return path


def test_the_dev_and_fixture_specs_load() -> None:
    assert spec_mod.load(WIDGET_SPEC).ref == "widget_reset@1"
    assert spec_mod.load(GADGET_SPEC).ref == "gadget_unjam@3"


def test_gather_tool_outside_tools_is_refused(tmp_path: Path) -> None:
    with pytest.raises(spec_mod.SpecError, match=r"gather\[0\]\.tool"):
        spec_mod.load(broken(tmp_path, tools=[]))


def test_owned_kind_without_a_playbook_is_refused(tmp_path: Path) -> None:
    with pytest.raises(spec_mod.SpecError, match=r"playbooks\.extra"):
        spec_mod.load(broken(tmp_path, owns=["stuck", "extra"]))


def test_missing_playbook_file_is_refused(tmp_path: Path) -> None:
    with pytest.raises(spec_mod.SpecError, match=r"playbooks\.stuck"):
        spec_mod.load(broken(tmp_path, playbooks={"stuck": "playbooks/nope.md"}))


def test_bad_expect_path_is_refused(tmp_path: Path) -> None:
    with pytest.raises(spec_mod.SpecError, match=r"expect\.state"):
        spec_mod.load(broken(tmp_path, expect={"state": "nothing.state"}))


def test_bad_task_reference_is_refused(tmp_path: Path) -> None:
    gather = [{"tool": "get_widget", "args": {"id": "task.nope"}, "into": "widget", "label": "w"}]
    with pytest.raises(spec_mod.SpecError, match=r"gather\[0\]\.args\.id"):
        spec_mod.load(broken(tmp_path, gather=gather))


def test_duplicate_into_is_refused(tmp_path: Path) -> None:
    step = {"tool": "get_widget", "args": {"id": "task.subject.id"}, "into": "widget", "label": "w"}
    with pytest.raises(spec_mod.SpecError, match=r"gather\[1\]\.into"):
        spec_mod.load(broken(tmp_path, gather=[step, dict(step)]))


def test_unknown_field_is_refused(tmp_path: Path) -> None:
    with pytest.raises(spec_mod.SpecError, match="colour"):
        spec_mod.load(broken(tmp_path, colour="red"))


def test_kind_args_key_must_be_in_kinds(tmp_path: Path) -> None:
    with pytest.raises(spec_mod.SpecError, match=r"kind_args: keys must be in kinds"):
        spec_mod.load(broken(tmp_path, kind_args={"delete": []}))


def test_system_prompt_shows_exact_kind_args() -> None:
    spec = spec_mod.load(WIDGET_SPEC).model_copy(
        update={
            "kinds": ["reset", "action_one", "action_two"],
            "kind_args": {
                "reset": [],
                "action_one": ["first", "second"],
                "action_two": ["third"],
            },
        }
    )
    assert (
        "Kinds you may propose: reset (args exactly: no args), "
        "action_one (args exactly: first, second), action_two (args exactly: third)."
    ) in system(spec)


@pytest.mark.parametrize("name", ["propose", "finish_task", "submit_report", "claim_task"])
def test_gate_tool_in_tools_is_refused(tmp_path: Path, name: str) -> None:
    raw = yaml.safe_load(WIDGET_SPEC.read_text())
    with pytest.raises(spec_mod.SpecError, match=r"tools\[\d+\]"):
        spec_mod.load(broken(tmp_path, tools=[*raw["tools"], name]))
