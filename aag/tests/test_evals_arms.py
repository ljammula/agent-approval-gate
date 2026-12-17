"""The with/without arms of a live eval: the decision judge, arm-stable selection, the live.v2 meta."""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any

import pytest

from aag import cli
from aag.adapters import recording
from aag.adapters.scripted import ScriptedModel
from aag.evals import case as case_mod
from aag.evals import live, provenance, runner
from aag.fakes.clock import FakeClock
from aag.runtime import spec as spec_mod
from aag.tests.conftest import ROOT, widget_spec

WIDGET = ROOT / "examples" / "minimal" / "agents" / "widget_reset"
SUPPORT = ROOT / "examples" / "support" / "agents" / "ticket_triage"


class FixedProbe:
    def take(self) -> live.Usage:
        return live.Usage(0.01, ["m1"])


def fake_clock() -> FakeClock:
    return FakeClock(runner.START)


def widget_case(name: str) -> case_mod.Case:
    [one] = [c for c in case_mod.load_dir(WIDGET / "evals") if c.name == name]
    return one


async def one_run(case: case_mod.Case) -> live.LiveRun:
    selection = live.Selection([case], [])
    [run] = await live.run_live(
        widget_spec(), selection, ScriptedModel(case.model), FixedProbe(), repeats=1,
        make_clock=fake_clock,
    )  # fmt: skip
    return run


async def test_the_decision_judge_ignores_steps_that_the_strict_judge_checks() -> None:
    propose = widget_case("propose")
    wants = propose.expect.model_copy(update={"steps": ["not", "the", "steps"]})
    case = propose.model_copy(update={"expect": wants})
    run = await one_run(case)
    assert not run.passed and run.mismatches  # strict
    assert run.decision_passed and run.decision_mismatches == []
    assert not run.passed_under("strict") and run.passed_under("decision")


async def test_the_decision_judge_still_fails_a_wrong_kind() -> None:
    propose = widget_case("propose")
    assert propose.expect.proposal is not None
    wrong = propose.expect.proposal.model_copy(update={"kind": "other"})
    case = propose.model_copy(update={"expect": propose.expect.model_copy(update={"proposal": wrong})})
    run = await one_run(case)
    assert not run.passed_under("decision") and not run.decision_passed
    assert any("proposal kind" in m for m in run.decision_mismatches)


async def test_a_run_records_its_fault_steps_and_model_calls() -> None:
    run = await one_run(widget_case("propose"))
    assert run.fault is None and run.steps and run.model_calls == 1
    as_json = run.as_json()
    assert {"fault", "steps", "model_calls", "decision_passed", "decision_mismatches"} <= set(as_json)


def test_the_document_is_live_v2_with_its_provenance() -> None:
    prov = live.Provenance("rid", "2026-11-29T10:00:00.000000+00:00", "abc", "claude 2.1", "f" * 64)
    doc = live.document(
        date="2026-11-29", example="x", agent="a", setting="claude-cli", repeats=1,
        selection=live.Selection([], []), runs=[], without="retrieval", judge="decision", provenance=prov,
    )  # fmt: skip
    meta = doc["meta"]
    assert (meta["schema"], meta["arm"], meta["judge"], meta["without"]) == (
        "live.v2", "without", "decision", "retrieval",
    )  # fmt: skip
    assert (meta["run_id"], meta["git_commit"], meta["cli_version"]) == ("rid", "abc", "claude 2.1")
    assert meta["cases_sha256"] == "f" * 64 and meta["started_at"].startswith("2026-11-29")
    with_arm = live.document(
        date="d", example="x", agent="a", setting="s", repeats=1, selection=live.Selection([], []), runs=[]
    )  # fmt: skip
    assert with_arm["meta"]["arm"] == "with"


def test_the_cases_hash_follows_the_case_files(tmp_path: Path) -> None:
    (tmp_path / "a.yaml").write_text("name: a\n")
    first = provenance.cases_sha256(tmp_path)
    assert provenance.cases_sha256(tmp_path) == first
    (tmp_path / "a.yaml").write_text("name: b\n")
    assert provenance.cases_sha256(tmp_path) != first


def test_the_provenance_asks_the_model_cli_for_its_version(tmp_path: Path) -> None:
    (tmp_path / "a.yaml").write_text("name: a\n")
    asked: list[list[str]] = []

    def output(argv: list[str]) -> str | None:
        asked.append(argv)
        return "v1"

    prov = provenance.collect(tmp_path, "codex-cli:gpt-x", output)
    assert ["codex", "--version"] in asked and prov.git_commit == "v1"
    assert len(prov.run_id) == 32 and prov.started_at


def all_cases() -> list[case_mod.Case]:
    return case_mod.load_dir(SUPPORT / "evals")


class Captured:
    """What a stubbed `live.run_live` was asked to run."""

    def __init__(self) -> None:
        self.calls: list[tuple[Any, live.Selection]] = []

    async def run_live(
        self, spec: Any, selection: live.Selection, model: Any, probe: Any, **kwargs: Any
    ) -> list[live.LiveRun]:
        self.calls.append((spec, selection))
        return []


def run_cli(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, extra: list[str], name: str
) -> tuple[Captured, dict[str, Any]]:
    captured = Captured()
    monkeypatch.setattr(recording, "live_model", lambda setting: (ScriptedModel([]), FixedProbe()))
    monkeypatch.setattr(live, "run_live", captured.run_live)
    monkeypatch.setattr(provenance, "command_output", lambda argv: None)
    out = tmp_path / name
    assert cli.main(["eval", str(SUPPORT), "--live", "--json", str(out), *extra]) in (0, 1)
    return captured, json.loads(out.read_text())


def test_the_without_arm_runs_the_with_arms_cases_each_with_its_own_expect(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    with_run, with_doc = run_cli(monkeypatch, tmp_path, ["--judge", "decision"], "with.json")
    without_run, without_doc = run_cli(
        monkeypatch, tmp_path, ["--judge", "decision", "--without", "prompt_chain"], "without.json"
    )
    assert without_doc["meta"]["cases_live"] == with_doc["meta"]["cases_live"]
    assert len(with_doc["meta"]["cases_live"]) > 1  # `Case.ablated` kept 1 of 13 here
    (with_spec, with_sel), (without_spec, without_sel) = with_run.calls[0], without_run.calls[0]
    assert (
        with_doc["meta"]["judge"] == "decision" and with_spec.chain is not None and without_spec.chain is None
    )
    by_name = {c.name: c for c in all_cases()}
    swapped = [
        c.name for c in by_name.values()
        if "prompt_chain" in c.without and c.without["prompt_chain"].expect != c.expect
    ]  # fmt: skip
    assert set(swapped) & set(with_doc["meta"]["cases_live"])  # a live case whose ablated expect differs
    assert [c.expect for c in without_sel.live] == [c.expect for c in with_sel.live]
    for case in without_sel.live:
        assert case.expect == by_name[case.name].expect
    assert (with_doc["meta"]["arm"], without_doc["meta"]["arm"]) == ("with", "without")
    assert with_doc["meta"]["cases_sha256"] == without_doc["meta"]["cases_sha256"]


def test_cases_filters_and_an_unknown_or_plumbing_case_is_an_error(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    live_names = [
        c.name for c in cli.select_live(spec_mod.load(SUPPORT / "spec.yaml"), all_cases(), None).live
    ]
    one, two = live_names[1], live_names[0]
    _, doc = run_cli(monkeypatch, tmp_path, ["--cases", f"{one}, {two}"], "f.json")
    assert doc["meta"]["cases_live"] == sorted([one, two])
    capsys.readouterr()
    assert cli.main(["eval", str(SUPPORT), "--live", "--cases", "no-such"]) == 2
    assert capsys.readouterr().err == "error: unknown case no-such\n"
    assert cli.main(["eval", str(SUPPORT), "--live", "--cases", f"{one},bad-json"]) == 2
    assert "not run live" in capsys.readouterr().err


def test_the_spec_hash_follows_the_spec_and_playbooks_but_not_the_cases(tmp_path: Path) -> None:
    (tmp_path / "evals").mkdir()
    (tmp_path / "spec.yaml").write_text("name: a\n")
    (tmp_path / "playbooks").mkdir()
    (tmp_path / "playbooks" / "p.md").write_text("one")
    (tmp_path / "evals" / "c.yaml").write_text("name: c\n")
    first = provenance.spec_sha256(tmp_path)
    (tmp_path / "evals" / "c.yaml").write_text("name: edited\n")
    assert provenance.spec_sha256(tmp_path) == first
    (tmp_path / "playbooks" / "p.md").write_text("two")
    assert provenance.spec_sha256(tmp_path) != first
    assert provenance.collect(tmp_path, "claude-cli", lambda argv: None).spec_sha256 != first


async def test_the_decision_judge_checks_the_report_count() -> None:
    propose = widget_case("propose")
    case = propose.model_copy(update={"expect": propose.expect.model_copy(update={"reports": 3})})
    run = await one_run(case)
    assert not run.decision_passed
    assert any("reports, want 3" in m for m in run.decision_mismatches)


@pytest.mark.parametrize("mode", [[], ["--live"]])
@pytest.mark.parametrize("args", [["--case", "no-such"], ["--cases", "no-such"], ["--cases", "wait,no-such"]])
def test_unknown_case(
    mode: list[str], args: list[str], tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    out = tmp_path / "out.json"
    assert cli.main(["eval", str(WIDGET), *mode, *args, "--json", str(out)]) == 2
    captured = capsys.readouterr()
    assert captured.err == "error: unknown case no-such\n"
    assert not captured.out
    assert not out.exists()


def test_scripted_json_without(tmp_path: Path) -> None:
    out = tmp_path / "out.json"
    name = next(c.name for c in all_cases() if c.ablated("prompt_chain").expect != c.expect)
    args = ["eval", str(SUPPORT), "--case", name, "--without", "prompt_chain"]
    assert cli.main([*args, "--json", str(out)]) == 0
    doc = json.loads(out.read_text())
    assert doc["without"] == "prompt_chain"
    assert doc["cases"] == [{"name": name, "passed": True}]
