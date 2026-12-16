from __future__ import annotations

from pathlib import Path

import pytest

from aag.runtime import spec as spec_mod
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
        ("ticket_triage", 5), ("ticket_triage", 5), ("order_exceptions", 5), ("ops_brief", 10),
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
    [without] = plan  # a pattern run never writes a partial with arm
    assert without.pattern == "reasoning" and without.repeats == 1
    assert set(without.cases or []) == {
        "refund-over-limit", "probe-near-limit", "probe-near-limit-unclear",
        "probe2-vote-cap-edge", "probe2-vote-window-last-day", "probe2-vote-over-cap-by-one",
    }  # fmt: skip


def test_with_adds_the_full_with_arm_of_the_agent() -> None:
    with_arm, without = matrix.plan(matrix.load(), DATE, only={"reasoning"}, with_arm=True)
    assert with_arm.pattern is None and with_arm.cases is None  # all live cases
    assert without.pattern == "reasoning"


def test_repeats_must_be_positive_and_a_pattern_must_exist() -> None:
    with pytest.raises(ValueError, match="at least 1"):
        matrix.plan(matrix.load(), DATE, repeats=0)
    with pytest.raises(ValueError, match="defines nope"):
        matrix.plan(matrix.load(), DATE, only={"nope", "reasoning"})


def test_the_command_runs_the_decision_judge_and_names_the_arm() -> None:
    plan = matrix.plan(matrix.load(), DATE, only={"retrieval"}, with_arm=True)
    argv = matrix.command(plan[1])
    assert argv[argv.index("--judge") + 1] == "decision"
    assert argv[argv.index("--without") + 1] == "retrieval"
    assert "policy-cited,policy-miss,refund-damaged,refund-changed-mind" in argv
    assert "--without" not in matrix.command(plan[0])


def test_the_call_estimate_counts_what_the_spec_adds() -> None:
    with_arm, without = matrix.plan(matrix.load(), DATE, repeats=1, only={"reasoning"}, with_arm=True)
    # chain 1 + decide 1 + two more ballots + critic 1 = 5 per task with the vote; 3 without it
    assert without.calls == 3 * len(without.cases or [])
    spec = spec_mod.load(matrix.ROOT / SUPPORT / "spec.yaml")
    live_count = len(matrix.live_cases(matrix.ROOT / SUPPORT, spec))
    assert with_arm.calls == live_count * 5  # the full live selection, not the pattern's cases


def test_the_bound_counts_the_loops_last_plan_call() -> None:
    """`while names := await choose(...)` (aag/runtime/investigate.py:64) ends on a plan call that returns no
    reads, so a loop capped at N steps makes N + 1 plan calls."""
    spec = spec_mod.load(matrix.ROOT / "examples/delivery/agents/order_exceptions/spec.yaml")
    assert spec.investigate is not None and spec.investigate.max_steps == 3
    assert matrix.calls_per_task(spec, "stuck") == 5  # 4 plan calls and one decide call
    assert matrix.calls_per_task(spec, "no_such_kind") == 1  # a kind the loop does not list never plans


def test_a_dry_run_prints_the_plan_and_runs_nothing(capsys: pytest.CaptureFixture[str]) -> None:
    def refuse(argv: list[str]) -> int:
        raise AssertionError(f"a dry run ran {argv}")

    assert main.main(["--dry-run", "--date", DATE], runner=refuse) == 0
    out = capsys.readouterr().out
    assert "15 runs" in out and "claude -p calls (nothing was run)" in out
    assert "ops_brief without orchestrator_workers" in out


def test_the_tiers_pair_has_its_own_model_and_its_own_files() -> None:
    plan = matrix.plan(matrix.load(), DATE, only={"resource_aware"}, with_arm=True)
    plain_with, plain_without, tiers_with, tiers_without = plan
    assert plain_with.model is None and plain_without.model is None
    setting = "claude-cli:small=haiku,large=sonnet"
    assert tiers_with.model == tiers_without.model == setting
    assert tiers_with.out.name == f"{DATE}-support-ticket_triage-tiers.json"
    assert tiers_without.out.name == f"{DATE}-support-ticket_triage-tiers-without-resource_aware.json"
    assert {r.out for r in (tiers_with, tiers_without)}.isdisjoint({plain_with.out, plain_without.out})
    assert matrix.command(tiers_without)[:2] == ["env", f"AAG_MODEL={setting}"]
    argv = matrix.command(tiers_without)
    assert argv[argv.index("--variant") + 1] == "tiers"  # written to meta.variant, which the report keys on
    assert "--variant" not in matrix.command(plain_without)
    assert matrix.command(plain_without)[0] == "uv"  # an entry without a model keeps the caller's AAG_MODEL
    assert setting in matrix.describe(tiers_with)


def test_a_model_and_a_variant_go_together() -> None:
    with pytest.raises(ValueError, match="set together"):
        matrix.MatrixAgent(dir=SUPPORT, model="claude-cli:haiku", without={"retrieval": ["policy-cited"]})
    with pytest.raises(ValueError, match="set together"):
        matrix.MatrixAgent(dir=SUPPORT, variant="tiers", without={"retrieval": ["policy-cited"]})


def test_an_unknown_pattern_is_an_error(capsys: pytest.CaptureFixture[str]) -> None:
    assert main.main(["--dry-run", "--pattern", "nope"]) == 2
    assert "defines nope" in capsys.readouterr().err
    assert main.main(["--dry-run", "--repeats", "0"]) == 2
    assert "at least 1" in capsys.readouterr().err


def test_a_stale_file_of_the_day_is_not_a_fresh_run(tmp_path: Path) -> None:
    out = tmp_path / "arm.json"
    out.write_text("{}")  # left by an earlier run of the same day
    run = matrix.Run("d", "e", "a", "p", ["c"], 1, out, 1)
    assert main.run_all([run], lambda argv: 0) == 1  # exited 0 but wrote nothing
    assert not out.exists()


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
