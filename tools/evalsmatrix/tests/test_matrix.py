from __future__ import annotations

from pathlib import Path

import pytest

from tools.evalsmatrix import main, matrix

DATE = "2026-11-30"
SUPPORT = "examples/support/agents/ticket_triage"


def test_the_committed_matrix_is_valid_and_covers_every_pattern_of_the_design() -> None:
    plan = matrix.plan(matrix.load(), DATE)
    withouts = {r.pattern for r in plan if r.pattern}
    assert withouts == {
        "prompt_chain", "retrieval", "reflection", "reasoning", "resource_aware", "planning", "agent_loop",
        "memory", "parallelization", "orchestrator_workers",
    }  # fmt: skip
    withs = [r for r in plan if r.pattern is None]
    assert [(r.agent, r.repeats) for r in withs] == [
        ("ticket_triage", 5), ("order_exceptions", 5), ("ops_brief", 10),
    ]  # fmt: skip
    assert all(r.cases is None for r in withs)


def test_file_names_follow_the_agent_and_the_arm() -> None:
    plan = matrix.plan(matrix.load(), DATE)
    names = {r.out.name for r in plan}
    assert f"{DATE}-support-ticket_triage.json" in names
    assert f"{DATE}-delivery-ops_brief.json" in names
    assert f"{DATE}-support-ticket_triage-without-prompt_chain.json" in names
    assert len(names) == len(plan)  # no two runs write one file


def test_repeats_override_and_pattern_filter() -> None:
    plan = matrix.plan(matrix.load(), DATE, repeats=1, only={"reasoning"})
    assert [r.pattern for r in plan] == [None, "reasoning"]
    assert {r.repeats for r in plan} == {1}
    with_arm, without = plan
    assert with_arm.cases is not None and without.cases is not None
    assert set(with_arm.cases) == set(without.cases) == {
        "refund-over-limit", "probe-near-limit", "probe-near-limit-unclear",
    }  # fmt: skip


def test_the_command_runs_the_decision_judge_and_names_the_arm() -> None:
    plan = matrix.plan(matrix.load(), DATE, only={"retrieval"})
    argv = matrix.command(plan[1])
    assert argv[argv.index("--judge") + 1] == "decision"
    assert argv[argv.index("--without") + 1] == "retrieval"
    assert "policy-cited,policy-miss,refund-damaged,refund-changed-mind" in argv
    assert "--without" not in matrix.command(plan[0])


def test_the_call_estimate_counts_what_the_spec_adds() -> None:
    with_arm, without = matrix.plan(matrix.load(), DATE, repeats=1, only={"reasoning"})
    # chain 1 + decide 1 + two more ballots + critic 1 = 5 per task with the vote; 3 without it
    assert with_arm.calls == 3 * 5
    assert without.calls == 3 * 3


def test_a_dry_run_prints_the_plan_and_runs_nothing(capsys: pytest.CaptureFixture[str]) -> None:
    def refuse(argv: list[str]) -> int:
        raise AssertionError(f"a dry run ran {argv}")

    assert main.main(["--dry-run", "--date", DATE], runner=refuse) == 0
    out = capsys.readouterr().out
    assert "13 runs" in out and "claude -p calls (nothing was run)" in out
    assert "ops_brief without orchestrator_workers" in out


def test_an_unknown_pattern_is_an_error(capsys: pytest.CaptureFixture[str]) -> None:
    assert main.main(["--dry-run", "--pattern", "nope"]) == 2
    assert "no run matches" in capsys.readouterr().err


def test_a_matrix_naming_a_case_that_does_not_run_live_or_a_pattern_the_spec_lacks_is_refused() -> None:
    bad = matrix.Matrix(
        repeats=1, agents=[matrix.MatrixAgent(dir=SUPPORT, without={"retrieval": ["bad-json"]})]
    )
    with pytest.raises(ValueError, match="do not run live"):
        matrix.plan(bad, DATE)
    unknown = matrix.Matrix(
        repeats=1, agents=[matrix.MatrixAgent(dir=SUPPORT, without={"memory": ["refund-damaged"]})]
    )
    with pytest.raises(ValueError, match="nothing to ablate"):
        matrix.plan(unknown, DATE)


def test_a_run_that_writes_no_file_is_a_failure_and_a_failed_pass_rate_is_not(tmp_path: Path) -> None:
    ok = matrix.Run("d", "e", "a", None, None, 1, tmp_path / "ok.json", 1)
    gone = matrix.Run("d", "e", "a", "p", ["c"], 1, tmp_path / "gone.json", 1)

    def fake(argv: list[str]) -> int:
        if "--without" not in argv:
            (tmp_path / "ok.json").write_text("{}")
            return 1  # some runs failed: normal
        return 0  # exit 0 but no file written

    assert main.run_all([ok], fake) == 0
    assert main.run_all([gone], fake) == 1
