from __future__ import annotations

import json
import shutil
from pathlib import Path
from typing import Any

import pytest

from aag import cli
from aag.adapters import recording
from aag.adapters.claude_cli import RunOutput
from aag.adapters.scripted import ScriptedModel
from aag.evals import case as case_mod
from aag.evals import live, runner
from aag.fakes.clock import FakeClock
from aag.tests.conftest import ROOT, widget_spec

WIDGET = ROOT / "examples" / "minimal" / "agents" / "widget_reset"
ENVELOPE = {
    "type": "result",
    "result": '{"action": "wait", "note": "fine"}',
    "total_cost_usd": 0.0125,
    "modelUsage": {"claude-sonnet-5-5": {"inputTokens": 3}},
    "usage": {"input_tokens": 3, "output_tokens": 4},
}


class FixedProbe:
    def __init__(self, cost: float | None, models: list[str]) -> None:
        self.usage = live.Usage(cost, models)

    def take(self) -> live.Usage:
        return self.usage


def fake_clock() -> FakeClock:
    return FakeClock(runner.START)


def widget_cases() -> list[case_mod.Case]:
    return case_mod.load_dir(WIDGET / "evals")


def test_selection_keeps_one_decision_cases_and_lists_the_rest() -> None:
    selection = live.select(widget_cases())
    assert [c.name for c in selection.live] == ["propose", "wait"]
    assert {name for name, _ in selection.skipped} == {
        "bad-json", "model-error", "off-list-kind", "tool-timeout",
    }  # fmt: skip
    assert all(why for _, why in selection.skipped)


def test_a_chained_spec_skips_the_scripted_extract_answer_when_selecting() -> None:
    [propose] = [c for c in widget_cases() if c.name == "propose"]
    chained = propose.model_copy(update={"model": [{"state": "on"}, *propose.model]})
    assert [c.name for c in live.select([chained]).live] == []  # two answers: plumbing
    assert [c.name for c in live.select([chained], chained=True).live] == ["propose"]


def test_a_critics_answers_and_equal_ballots_are_not_extra_decisions() -> None:
    [propose] = [c for c in widget_cases() if c.name == "propose"]
    verdict = {"step": "evaluate", "reply": {"items": [], "reason_supported": True}}
    voted = propose.model_copy(update={"model": [*propose.model] * 3 + [verdict]})
    assert [c.name for c in live.select([voted]).live] == ["propose"]
    differing = {**propose.model[0], "reason": "another reason"}
    split = propose.model_copy(update={"model": [*propose.model, differing]})
    assert live.select([split]).live == []  # two different decisions: plumbing


def test_the_plan_answers_of_the_investigate_loop_are_not_extra_decisions() -> None:
    [propose] = [c for c in widget_cases() if c.name == "propose"]
    planned = propose.model_copy(update={"model": [{"next": ["get_feed"]}, {"next": []}, *propose.model]})
    assert [c.name for c in live.select([planned]).live] == ["propose"]


def test_a_case_that_scripts_a_redraft_is_not_run_live() -> None:
    [propose] = [c for c in widget_cases() if c.name == "propose"]
    redraft = {"step": "optimize", "reply": propose.model[0]}
    redrafted = propose.model_copy(update={"model": [*propose.model, redraft]})
    [(name, why)] = live.select([redrafted]).skipped
    assert name == "propose" and "redraft" in why


def test_selection_by_case_name() -> None:
    assert [c.name for c in live.select(widget_cases(), "wait").live] == ["wait"]
    assert live.select(widget_cases(), "no-such-case") == live.Selection([], [])


def test_recorder_reads_cost_and_model_ids_from_the_envelope() -> None:
    def fake(argv: list[str], stdin: str, env: dict[str, str], timeout_s: float) -> RunOutput:
        return RunOutput(0, json.dumps(ENVELOPE), "")

    recorder = recording.ClaudeRecorder(runner=fake)
    out = recorder.run(["claude"], "prompt", {}, 1.0)
    assert out.stdout == json.dumps(ENVELOPE)
    recorder.run(["claude"], "prompt", {}, 1.0)
    usage = recorder.take()
    assert usage.cost_usd == pytest.approx(0.025)
    assert usage.models == ["claude-sonnet-5-5"]
    assert recorder.take() == live.Usage(None, [])  # take() starts the next run clean


def test_recorder_ignores_an_answer_that_is_not_an_envelope() -> None:
    recorder = recording.ClaudeRecorder(runner=lambda *_: RunOutput(1, "boom", "err"))
    recorder.run(["claude"], "", {}, 1.0)
    assert recorder.take() == live.Usage(None, [])


async def test_a_live_run_records_cost_model_and_proposal() -> None:
    selection = live.select(widget_cases(), "propose")
    [propose] = selection.live
    model = ScriptedModel(propose.model)
    runs = await live.run_live(
        widget_spec(), selection, model, FixedProbe(0.01, ["m1"]), repeats=1, make_clock=fake_clock
    )  # fmt: skip
    [run] = runs
    assert run.passed and run.sent_proposal
    assert (run.case, run.outcome, run.kind) == ("propose", "proposed", "reset")
    assert (run.cost_usd, run.models) == (0.01, ["m1"])
    assert run.wall_ms >= 0


async def test_a_wrong_answer_is_a_failed_run_with_mismatches() -> None:
    selection = live.select(widget_cases(), "propose")
    model = ScriptedModel([{"action": "wait", "note": "idle"}])
    [run] = await live.run_live(
        widget_spec(), selection, model, FixedProbe(None, []), repeats=1, make_clock=fake_clock
    )  # fmt: skip
    assert not run.passed and not run.sent_proposal
    assert run.mismatches and run.kind is None


async def test_the_json_document_has_meta_not_run_live_and_every_run() -> None:
    selection = live.select(widget_cases())
    answers: list[Any] = [c.model[0] for c in selection.live for _ in range(2)]
    runs = await live.run_live(
        widget_spec(), selection, ScriptedModel(answers), FixedProbe(0.5, ["m1"]), repeats=2,
        make_clock=fake_clock,
    )  # fmt: skip
    doc = live.document(
        date="2026-11-27", example="minimal", agent="widget_reset", setting="claude-cli", repeats=2,
        selection=selection, runs=runs,
    )  # fmt: skip
    assert set(doc) == {"meta", "runs"}
    assert doc["meta"]["cases_live"] == ["propose", "wait"]
    assert {r["case"] for r in doc["meta"]["not_run_live"]} == {
        "bad-json", "model-error", "off-list-kind", "tool-timeout",
    }  # fmt: skip
    assert len(doc["runs"]) == 4
    assert set(doc["runs"][0]) == {
        "case", "repeat", "passed", "mismatches", "outcome", "kind", "args", "sent_proposal",
        "total_cost_usd", "models", "wall_ms", "fault", "steps", "model_calls", "decision_passed",
        "decision_mismatches",
    }  # fmt: skip
    json.dumps(doc)


@pytest.mark.parametrize("setting", ["scripted:x.yaml", "anthropic", "claude-api:sonnet", "openai"])
def test_live_refuses_any_setting_but_a_cli(setting: str) -> None:
    with pytest.raises(ValueError, match="claude-cli"):
        recording.live_model(setting)


def test_the_command_refuses_a_non_cli_model_setting(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setenv("AAG_MODEL", "scripted:x.yaml")
    assert cli.main(["eval", str(WIDGET), "--live"]) == 2
    assert "claude-cli" in capsys.readouterr().err


def test_cli_models_are_accepted() -> None:
    assert recording.refuse_unless_cli("claude-cli") == ("claude-cli", "")
    assert recording.refuse_unless_cli("codex-cli:gpt-x") == ("codex-cli", "gpt-x")


def test_scripted_eval_is_unchanged(capsys: pytest.CaptureFixture[str]) -> None:
    assert cli.main(["eval", str(WIDGET)]) == 0
    out = capsys.readouterr().out
    assert out.strip().splitlines()[-1] == "6 passed, 0 failed"
    [rig] = runner.build(widget_cases()[:1], ScriptedModel)
    assert rig.deps.source == "scripted"
    assert isinstance(rig.deps.clock, FakeClock)


def test_example_name_comes_from_the_agent_path(tmp_path: Path) -> None:
    assert cli.example_name(WIDGET) == "minimal"
    assert cli.example_name(tmp_path) == tmp_path.name


def test_the_command_writes_the_json_for_a_fake_live_model(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    [wait] = live.select(widget_cases(), "wait").live
    monkeypatch.setattr(
        recording, "live_model", lambda setting: (ScriptedModel(wait.model * 2), FixedProbe(0.02, ["m1"]))
    )
    out = tmp_path / "r" / "out.json"
    code = cli.main(["eval", str(WIDGET), "--live", "--case", "wait", "--repeats", "2", "--json", str(out)])
    assert code == 0
    doc = json.loads(out.read_text())
    assert doc["meta"]["example"] == "minimal" and doc["meta"]["setting"] == "claude-cli"
    assert [r["case"] for r in doc["runs"]] == ["wait", "wait"]
    text = capsys.readouterr().out
    assert "live: wait" in text and "2 of 2 runs passed" in text


def test_a_case_that_is_not_run_live_is_refused(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setattr(recording, "live_model", lambda setting: (ScriptedModel([]), FixedProbe(None, [])))
    out = tmp_path / "out.json"
    assert cli.main(["eval", str(WIDGET), "--live", "--case", "bad-json", "--json", str(out)]) == 2
    assert "not run live" in capsys.readouterr().err
    assert not out.exists()


def test_a_call_with_no_reported_cost_makes_the_run_cost_unknown() -> None:
    answers = iter([RunOutput(1, "boom", "err"), RunOutput(0, json.dumps(ENVELOPE), "")])
    recorder = recording.ClaudeRecorder(runner=lambda *_: next(answers))
    recorder.run(["claude"], "", {}, 1.0)
    recorder.run(["claude"], "", {}, 1.0)
    usage = recorder.take()
    assert usage.cost_usd is None
    assert usage.models == ["claude-sonnet-5-5"]


def test_the_recorder_is_safe_for_calls_on_threads_at_once() -> None:
    import threading

    def fake(argv: list[str], stdin: str, env: dict[str, str], timeout_s: float) -> RunOutput:
        return RunOutput(0, json.dumps({**ENVELOPE, "total_cost_usd": 0.5}), "")

    recorder = recording.ClaudeRecorder(runner=fake)
    threads = [
        threading.Thread(target=lambda: [recorder.run(["c"], "", {}, 1.0) for _ in range(200)])
        for _ in range(8)
    ]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    assert recorder.take().cost_usd == pytest.approx(0.5 * 1600)


async def test_prompt_checks_marked_scripted_only_are_skipped_in_a_live_run() -> None:
    [propose] = [c for c in widget_cases() if c.name == "propose"]
    wants = propose.expect.model_copy(update={"prompt_contains": ["text no prompt holds"]})
    plain = propose.model_copy(update={"expect": wants})
    marked = propose.model_copy(update={"expect": wants.model_copy(update={"prompts_scripted_only": True})})
    for case, live_bad, scripted_bad in [(plain, True, True), (marked, False, True)]:
        for source, want_bad in [("live", live_bad), ("scripted", scripted_bad)]:
            [rig] = runner.build([case], ScriptedModel, make_clock=fake_clock, source=source)
            await runner.work(widget_spec(), [rig])
            assert any("lacks" in m for m in runner.mismatches(rig)) is want_bad


AGENT_SPECS = sorted(ROOT.glob("examples/*/agents/*/spec.yaml"))


@pytest.mark.parametrize("spec_path", AGENT_SPECS, ids=lambda p: p.parent.name)
def test_every_live_case_fakes_every_read_the_investigate_loop_may_name(spec_path: Path) -> None:
    # A scripted plan names the reads the case author chose, but a live model may name any listed read;
    # one with no fake ends the run as a tool_error, which then counts against the agent.
    from aag.runtime import spec as spec_mod

    spec = spec_mod.load(spec_path)
    if spec.investigate is None:
        pytest.skip("no investigate loop")
    tools = {t.tool for t in spec.investigate.tools}
    selection = cli.select_live(spec, case_mod.load_dir(spec_path.parent / "evals"), None)
    missing = {
        c.name: sorted(tools - set(c.tools))
        for c in selection.live
        if c.task.kind in spec.investigate.kinds and tools - set(c.tools)
    }
    assert missing == {}


@pytest.mark.parametrize(
    ("args", "names"),
    [
        (["--case", "wait"], ["wait"]),
        (["--cases", " wait, bad-json "], ["bad-json", "wait"]),
        (["--cases", "wait,bad-json", "--case", "wait"], ["bad-json", "wait"]),
    ],
)
def test_scripted_selection(args: list[str], names: list[str], capsys: pytest.CaptureFixture[str]) -> None:
    assert cli.main(["eval", str(WIDGET), *args]) == 0
    assert capsys.readouterr().out.splitlines() == [
        *(f"ok   {n}" for n in names),
        f"{len(names)} passed, 0 failed",
    ]


@pytest.mark.parametrize(
    ("flag", "value"),
    [("--repeats", "5"), ("--repeats", "2"), ("--judge", "strict"), ("--judge", "decision")],
)
def test_live_only_flags(flag: str, value: str, capsys: pytest.CaptureFixture[str]) -> None:
    assert cli.main(["eval", str(WIDGET), flag, value]) == 2
    captured = capsys.readouterr()
    assert captured.err == f"error: {flag} requires --live\n"
    assert not captured.out


def test_zero_live_repeats(capsys: pytest.CaptureFixture[str]) -> None:
    assert cli.main(["eval", str(WIDGET), "--live", "--repeats", "0"]) == 2
    assert "--repeats must be at least 1" in capsys.readouterr().err


def test_scripted_json(tmp_path: Path) -> None:
    out = tmp_path / "results" / "r.json"
    assert cli.main(["eval", str(WIDGET), "--case", "wait", "--json", str(out)]) == 0
    assert json.loads(out.read_text()) == {
        "agent": "widget_reset",
        "without": None,
        "cases": [{"name": "wait", "passed": True}],
    }


def test_failed_scripted_json(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    agent = shutil.copytree(WIDGET, tmp_path / "agent")
    case = agent / "evals" / "wait.yaml"
    case.write_text(case.read_text().replace("proposals: 0", "proposals: 1"))
    args = ["eval", str(agent), "--cases", "wait,bad-json"]
    assert cli.main(args) == 1
    summary = capsys.readouterr().out
    out = tmp_path / "out.json"
    assert cli.main([*args, "--json", str(out)]) == 1
    assert capsys.readouterr().out == summary
    passed, failed = json.loads(out.read_text())["cases"]
    assert passed == {"name": "bad-json", "passed": True}
    assert failed["name"] == "wait" and failed["passed"] is False
    assert "0 proposals, want 1" in failed["failure"]


def test_scripted_json_write_error(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    assert cli.main(["eval", str(WIDGET), "--case", "wait", "--json", str(tmp_path)]) == 2
    assert str(tmp_path) in capsys.readouterr().err
