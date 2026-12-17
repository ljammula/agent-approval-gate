"""Behaviour 1: a spec that cannot work is refused, naming the field."""

from __future__ import annotations

from pathlib import Path

import pytest
import yaml

from aag.runtime import spec as spec_mod
from aag.runtime.prompt import system
from aag.tests.conftest import GADGET_SPEC, ROOT, WIDGET_SPEC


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


def loop(**changes: object) -> dict[str, object]:
    """A valid `investigate` block over the widget spec's tools, with `changes` applied."""
    item = {"tool": "get_feed", "args": {"id": "widget.feed_id"}, "into": "feed", "label": "Feed"}
    return {"kinds": ["stuck"], "max_steps": 2, "tools": [item], **changes}


def investigating(tmp_path: Path, block: dict[str, object], **more: object) -> Path:
    raw = yaml.safe_load(WIDGET_SPEC.read_text())
    return broken(tmp_path, tools=[*raw["tools"], "get_feed", "get_other"], investigate=block, **more)


def test_a_valid_investigate_block_loads(tmp_path: Path) -> None:
    spec = spec_mod.load(investigating(tmp_path, loop()))
    assert spec.investigate is not None and spec.investigate.kinds == ["stuck"]
    assert spec.investigate.plan == "validate_before_run"


@pytest.mark.parametrize("steps", [0, 7])
def test_max_steps_outside_one_to_six_is_refused(tmp_path: Path, steps: int) -> None:
    with pytest.raises(spec_mod.SpecError, match=r"investigate\.max_steps"):
        spec_mod.load(investigating(tmp_path, loop(max_steps=steps)))


@pytest.mark.parametrize("name", ["propose", "finish_task", "submit_report", "claim_task"])
def test_gate_tool_in_investigate_tools_is_refused(tmp_path: Path, name: str) -> None:
    item = {"tool": name, "args": {}, "into": "feed", "label": "x"}
    with pytest.raises(spec_mod.SpecError, match=r"investigate\.tools\[0\]\.tool"):
        spec_mod.load(investigating(tmp_path, loop(tools=[item])))


def test_investigate_kind_outside_owns_is_refused(tmp_path: Path) -> None:
    with pytest.raises(spec_mod.SpecError, match=r"investigate\.kinds"):
        spec_mod.load(investigating(tmp_path, loop(kinds=["elsewhere"])))


def test_investigate_tool_outside_tools_or_also_gathered_is_refused(tmp_path: Path) -> None:
    item = {"tool": "get_nothing", "args": {}, "into": "feed", "label": "x"}
    with pytest.raises(spec_mod.SpecError, match=r"investigate\.tools\[0\]\.tool"):
        spec_mod.load(investigating(tmp_path, loop(tools=[item])))
    gathered = {"tool": "get_widget", "args": {}, "into": "feed", "label": "x"}
    with pytest.raises(spec_mod.SpecError, match=r"also read by gather"):
        spec_mod.load(investigating(tmp_path, loop(tools=[gathered])))


def test_investigate_into_must_be_unique_across_the_spec(tmp_path: Path) -> None:
    clash = {"tool": "get_feed", "args": {}, "into": "widget", "label": "x"}
    with pytest.raises(spec_mod.SpecError, match=r"investigate\.tools\[0\]\.into"):
        spec_mod.load(investigating(tmp_path, loop(tools=[clash])))
    twice = [
        {"tool": "get_feed", "args": {}, "into": "a", "label": "x"},
        {"tool": "get_other", "args": {}, "into": "a", "label": "y"},
    ]
    with pytest.raises(spec_mod.SpecError, match=r"investigate\.tools\[1\]\.into"):
        spec_mod.load(investigating(tmp_path, loop(tools=twice)))


@pytest.mark.parametrize("ref", ["nothing.id", "task.nope", "a literal"])
def test_investigate_arguments_must_start_at_the_task_or_a_gathered_name(tmp_path: Path, ref: str) -> None:
    item = {"tool": "get_feed", "args": {"id": ref}, "into": "feed", "label": "x"}
    with pytest.raises(spec_mod.SpecError, match=r"investigate\.tools\[0\]\.args\.id"):
        spec_mod.load(investigating(tmp_path, loop(tools=[item])))


def test_investigate_label_must_not_repeat_any_other_prompt_label(tmp_path: Path) -> None:
    gathered_label = yaml.safe_load(WIDGET_SPEC.read_text())["gather"][0]["label"]
    for label, more in [(gathered_label, {}), ("Earlier proposals on this subject", {"memory": "ledger"})]:
        item = {"tool": "get_feed", "args": {}, "into": "feed", "label": label}
        with pytest.raises(spec_mod.SpecError, match=r"investigate\.tools\[0\]\.label"):
            spec_mod.load(investigating(tmp_path, loop(tools=[item]), **more))
    twice = [
        {"tool": "get_feed", "args": {}, "into": "a", "label": "Same"},
        {"tool": "get_other", "args": {}, "into": "b", "label": "Same"},
    ]
    with pytest.raises(spec_mod.SpecError, match=r"investigate\.tools\[1\]\.label"):
        spec_mod.load(investigating(tmp_path, loop(tools=twice)))


@pytest.mark.parametrize("field", ["tool_timeout_s", "model_timeout_s"])
@pytest.mark.parametrize("value", [0, -5, float("nan"), float("inf"), float("-inf")])
def test_a_non_positive_or_non_finite_timeout_is_refused(tmp_path: Path, field: str, value: float) -> None:
    with pytest.raises(spec_mod.SpecError, match=rf"limits\.{field}"):
        spec_mod.load(broken(tmp_path, limits={field: value}))


def test_a_small_positive_timeout_loads_and_defaults_stay(tmp_path: Path) -> None:
    assert spec_mod.load(broken(tmp_path, limits={"tool_timeout_s": 0.5})).limits.tool_timeout_s == 0.5
    defaults = spec_mod.load(WIDGET_SPEC).limits
    assert (defaults.tool_timeout_s, defaults.model_timeout_s) == (10, 180)


@pytest.mark.parametrize(
    "path", sorted(ROOT.glob("examples/*/agents/*/spec.yaml")), ids=lambda p: p.parent.name
)
def test_every_example_spec_loads(path: Path) -> None:
    spec_mod.load(path)


def test_load_raises_first_schema_error(tmp_path: Path) -> None:
    with pytest.raises(spec_mod.SpecError) as caught:
        spec_mod.load(broken(tmp_path, alpha=True, beta=True))
    assert caught.value.field == "alpha"
    assert str(caught.value) == "alpha: Extra inputs are not permitted"


def multiple_group_errors(tmp_path: Path) -> Path:
    step = {"tool": "get_widget", "args": {}, "into": "widget", "label": "w"}
    return broken(
        tmp_path,
        playbooks={},
        tools=["propose"],
        gather=[step, dict(step)],
        expect={"state": "nothing.state"},
        kind_args={"delete": []},
        kinds=[],
    )


def test_load_raises_first_semantic_error(tmp_path: Path) -> None:
    with pytest.raises(spec_mod.SpecError) as caught:
        spec_mod.load(broken(tmp_path, tools=[], kind_args={"delete": []}))
    assert str(caught.value) == "gather[0].tool: 'get_widget' is not in tools"
    with pytest.raises(spec_mod.SpecError) as caught:
        spec_mod.load(multiple_group_errors(tmp_path))
    assert str(caught.value) == "playbooks.stuck: an owned task kind needs a playbook"


@pytest.mark.parametrize(
    "caps",
    [
        {"task_seconds": 30},
        {"task_seconds": 0.25},
        {"task_tokens": 2},
        {"task_tokens": 2, "task_seconds": 30},
    ],
)
def test_budget_caps_load(tmp_path: Path, caps: dict[str, float]) -> None:
    budget = spec_mod.load(broken(tmp_path, budget=caps)).budget
    assert budget is not None
    assert budget.task_tokens == caps.get("task_tokens")
    assert budget.task_seconds == caps.get("task_seconds")


@pytest.mark.parametrize(
    "value", [0, -1, float("nan"), float("inf"), float("-inf"), None, True, False, "30", "slow", [], {}]
)
def test_bad_task_seconds_names_the_field(tmp_path: Path, value: object) -> None:
    with pytest.raises(spec_mod.SpecError) as caught:
        spec_mod.load(broken(tmp_path, budget={"task_seconds": value}))
    assert caught.value.field == "budget.task_seconds"


@pytest.mark.parametrize(
    "budget", [{}, {"tiers": {"decide": "small"}}, {"task_tokens": None, "task_seconds": 1}]
)
def test_budget_requires_caps_and_refuses_null_tokens(tmp_path: Path, budget: dict[str, object]) -> None:
    with pytest.raises(spec_mod.SpecError, match="budget"):
        spec_mod.load(broken(tmp_path, budget=budget))
