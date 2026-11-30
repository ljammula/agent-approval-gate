"""The with/without report: verdicts, refused pairs, file ordering, patterns.json."""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any

import pytest

from tools.evalsreport import load, main, render
from tools.evalsreport.stats import PairError, pattern_stats, verdict

SHA = "a" * 64


def run(
    case: str, repeat: int, *, ok: bool = True, cost: float | None = 0.1, wall_ms: int = 1000
) -> dict[str, Any]:
    return {
        "case": case, "repeat": repeat, "passed": ok, "decision_passed": ok, "mismatches": [],
        "decision_mismatches": [], "outcome": "proposed", "kind": "k", "args": None,
        "sent_proposal": True, "total_cost_usd": cost, "models": ["m1"], "wall_ms": wall_ms,
    }  # fmt: skip


def arm(
    passes: int, n: int = 10, *, pattern: str | None = None, sha: str = SHA, models: list[str] | None = None,
    cost: float | None = 0.1, started_at: str = "2026-11-30T10:00:00.000000+00:00",
    cases: tuple[str, ...] = ("c1",), judge: str = "decision", spec: str = "s" * 64,
    setting: str | None = "claude-cli", variant: str | None = None,
) -> dict[str, Any]:  # fmt: skip
    """An arm of `n` runs over `cases` (n split evenly), `passes` of them passing, in file order."""
    per_case = n // len(cases)
    runs = [run(c, i, cost=cost) for c in cases for i in range(per_case)]
    for r in runs[passes:]:
        r["passed"] = r["decision_passed"] = False
    return {
        "meta": {
            "schema": "live.v2", "started_at": started_at, "arm": "with" if pattern is None else "without",
            "without": pattern, "date": started_at[:10], "example": "support", "agent": "triage",
            "models": models if models is not None else ["m1"], "cases_sha256": sha, "repeats": per_case,
            "cases_live": list(cases), "not_run_live": [], "setting": setting, "judge": judge,
            "spec_sha256": spec, "variant": variant,
        },
        "runs": runs,
    }  # fmt: skip


def stats(with_pass: int, without_pass: int, **kw: Any) -> Any:
    return pattern_stats(arm(with_pass), arm(without_pass, pattern="retrieval", **kw))


def test_a_win_a_loss_and_a_tie_on_the_passes() -> None:
    assert stats(9, 6).verdict == "win"  # d = 3, bar max(2, 1.0)
    assert stats(5, 8).verdict == "loss"
    assert stats(8, 7).verdict == "tie"  # d = 1 is under the bar of 2


def test_the_bar_is_ten_percent_of_n_when_that_is_over_two() -> None:
    assert verdict(30, 20, 17, 0.1, 0.1) == "win"  # d = 3 is exactly 10% of 30
    assert verdict(40, 20, 16, 0.1, 0.1) == "win"
    assert verdict(40, 20, 17, 0.1, 0.1) == "tie"  # d = 3 under the bar of 4


def test_cost_decides_a_tie_on_the_passes() -> None:
    assert verdict(10, 8, 8, 0.12, 0.10) == "loss"  # 20% dearer
    assert verdict(10, 8, 8, 0.08, 0.10) == "win"  # 20% cheaper
    assert verdict(10, 8, 8, 0.105, 0.10) == "tie"
    assert verdict(10, 8, 8, 0.11, 0.10) == "tie"  # exactly 1.10 is not above 1.10
    assert verdict(10, 8, 8, 1.0, 0.10) == "loss"


def test_the_passes_beat_the_cost() -> None:
    assert verdict(10, 9, 5, 5.0, 0.1) == "win"  # a win on passes, however dear
    assert verdict(10, 5, 9, 0.01, 0.1) == "loss"


def test_an_unknown_cost_renders_n_a_and_cannot_decide() -> None:
    s = pattern_stats(arm(8), arm(8, pattern="retrieval", cost=None))
    assert s.cost_with == pytest.approx(0.1) and s.cost_without is None and s.verdict == "tie"
    assert "n/a" in "\n".join(render.pattern_table([s]))


def test_mismatched_case_files_or_models_are_refused() -> None:
    with pytest.raises(PairError, match="cases_sha256"):
        pattern_stats(arm(8), arm(8, pattern="retrieval", sha="b" * 64))
    with pytest.raises(PairError, match="different models"):
        pattern_stats(arm(8, setting=None), arm(8, pattern="retrieval", setting=None, models=["m2"]))
    legacy = arm(8, sha="")
    with pytest.raises(PairError, match="cases_sha256"):
        pattern_stats(legacy, arm(8, pattern="retrieval", sha=""))


def test_a_pair_is_compared_on_the_model_setting_when_both_files_carry_it() -> None:
    tiers = "claude-cli:small=haiku,large=sonnet"
    # a with arm on two models and a without arm that ran its tiers on one: the same setting, so comparable
    with_tiers = arm(8, setting=tiers, models=["claude-haiku", "claude-sonnet"])
    without_tiers = arm(8, pattern="resource_aware", setting=tiers, models=["claude-haiku"])
    assert pattern_stats(with_tiers, without_tiers).pattern == "resource_aware"
    # different settings are refused, even when the models seen are equal
    with pytest.raises(PairError, match="different settings"):
        pattern_stats(arm(8, setting=tiers), arm(8, pattern="resource_aware", setting="claude-cli"))
    # a file with no setting (before live.v2 recorded it) falls back to the models
    with pytest.raises(PairError, match="different models"):
        pattern_stats(arm(8, setting=None), arm(8, pattern="retrieval", setting=None, models=["m2"]))
    assert pattern_stats(arm(8, setting=None), arm(8, pattern="retrieval", setting=None)).n == 10


def test_a_without_arm_with_a_case_the_with_arm_lacks_is_refused() -> None:
    with pytest.raises(PairError, match="lacks: c9"):
        pattern_stats(arm(8, cases=("c1",)), arm(8, 20, pattern="retrieval", cases=("c1", "c9")))


def test_arms_judged_differently_or_on_different_specs_are_refused() -> None:
    with pytest.raises(PairError, match="judged differently"):
        pattern_stats(arm(8, judge="strict"), arm(8, pattern="retrieval"))
    with pytest.raises(PairError, match="spec_sha256"):
        pattern_stats(arm(8), arm(8, pattern="retrieval", spec="t" * 64))
    missing = arm(8)
    del missing["meta"]["spec_sha256"]
    with pytest.raises(PairError, match="spec_sha256"):
        pattern_stats(missing, arm(8, pattern="retrieval", spec=""))


def test_cost_never_overrules_the_passes() -> None:
    assert verdict(30, 10, 9, 0.2, 0.1) == "tie"  # one pass ahead, 2x dearer: not a loss
    assert verdict(30, 9, 10, 0.05, 0.1) == "tie"  # one behind, cheaper: not a win
    assert verdict(30, 11, 10, 0.05, 0.1) == "win"  # ahead and cheaper
    assert verdict(30, 9, 10, 0.2, 0.1) == "loss"  # behind and dearer
    assert "a smaller pass difference that cost opposes is a tie" in render.VERDICT_RULE


def test_the_pair_is_compared_over_the_cases_both_ran() -> None:
    full = arm(10, 20, cases=("c1", "c2", "c3", "c4"))  # 5 runs of each
    probe = arm(2, 10, pattern="retrieval", cases=("c2", "c3"))
    s = pattern_stats(full, probe)
    assert s.cases == ["c2", "c3"] and s.n == 10
    assert s.pass_with == 5 and s.pass_without == 2  # the with file passes its first ten runs: c1, c2
    with pytest.raises(PairError, match="runs with"):
        pattern_stats(arm(8, 10), arm(4, 5, pattern="retrieval"))


def write(directory: Path, name: str, doc: dict[str, Any]) -> None:
    (directory / name).write_text(json.dumps(doc))


def test_files_of_one_day_are_ordered_by_start_time_not_by_name(tmp_path: Path) -> None:
    early = arm(1, started_at="2026-11-30T09:00:00.000000+00:00")
    late = arm(2, started_at="2026-11-30T18:00:00.000000+00:00")
    write(tmp_path, "2026-11-30-support-triage.json", late)  # the earlier name holds the later run
    write(tmp_path, "2026-11-30-support-triage-z.json", early)
    [(path, doc)] = load.newest_with_arms(tmp_path)
    assert doc is not None and path.name == "2026-11-30-support-triage.json"


def test_a_file_without_started_at_is_older_than_a_v2_file_of_its_day(tmp_path: Path) -> None:
    old = arm(1)
    del old["meta"]["started_at"]
    write(tmp_path, "2026-11-30-support-triage-b.json", old)
    write(tmp_path, "2026-11-30-support-triage-a.json", arm(2))
    [(path, _)] = load.newest_with_arms(tmp_path)
    assert path.name == "2026-11-30-support-triage-a.json"


def test_patterns_json_in_the_results_directory_does_not_break_loading(tmp_path: Path) -> None:
    write(tmp_path, "2026-11-30-support-triage.json", arm(8))
    (tmp_path / "patterns.json").write_text("{}\n")
    assert [p.name for p, _ in load.newest_with_arms(tmp_path)] == ["2026-11-30-support-triage.json"]


def layout(tmp_path: Path, files: dict[str, dict[str, Any]]) -> tuple[Path, Path, Path]:
    (tmp_path / "README.md").write_text(f"x\n{main.START}\n{main.END}\n")
    evals, red = tmp_path / "evals" / "results", tmp_path / "red"
    evals.mkdir(parents=True)
    red.mkdir()
    for name, doc in files.items():
        write(evals, name, doc)
    return tmp_path, evals, red


def test_patterns_json_pairs_the_newest_files_and_joins_the_check(tmp_path: Path) -> None:
    root, evals, red = layout(
        tmp_path,
        {
            "2026-11-30-support-triage.json": arm(9, 10),
            "2026-11-30-support-triage-without-retrieval.json": arm(5, 10, pattern="retrieval"),
        },
    )
    want = main.expected(root, evals, red)
    entry = json.loads(want[evals / "patterns.json"])["retrieval"]
    assert (entry["with"], entry["without"], entry["n"], entry["verdict"]) == (9, 5, 10, "win")
    assert entry["better"] == "higher" and entry["cases"] == ["c1"]
    assert entry["sources"] == {
        "with": "evals/results/2026-11-30-support-triage.json",
        "without": "evals/results/2026-11-30-support-triage-without-retrieval.json",
    }
    text = want[root / "EVALS.md"]
    assert "## Patterns, with and without" in text and "| retrieval | support/triage |" in text
    assert "| Patterns measured with and without | 1 win |" in want[root / "README.md"]
    assert "measures the cap only" in text and "in-memory fakes" in text
    for path, body in want.items():  # --check covers patterns.json: a hand edit is stale
        path.write_text(body)
    assert main.expected(root, evals, red) == want
    (evals / "patterns.json").write_text("{}\n")
    assert main.expected(root, evals, red)[evals / "patterns.json"] != "{}\n"


def test_a_variant_pair_is_its_own_row_and_leaves_the_plain_pair_and_the_readme_alone(tmp_path: Path) -> None:
    plain = {
        "2026-11-30-support-triage.json": arm(9, 10),
        "2026-11-30-support-triage-without-resource_aware.json": arm(5, 10, pattern="resource_aware"),
    }
    tiers = {
        "2026-11-30-support-triage-tiers.json": arm(7, 10, variant="tiers", setting="claude-cli:small=a"),
        "2026-11-30-support-triage-tiers-without-resource_aware.json": arm(
            2, 10, pattern="resource_aware", variant="tiers", setting="claude-cli:small=a"
        ),
    }
    for sub in ("a", "b"):
        (tmp_path / sub).mkdir()
    alone = main.expected(*layout(tmp_path / "a", plain))
    both = main.expected(*layout(tmp_path / "b", {**plain, **tiers}))

    def by_name(want: dict[Path, str], name: str) -> str:
        return next(v for k, v in want.items() if k.name == name)

    entries = json.loads(by_name(both, "patterns.json"))
    assert sorted(entries) == ["resource_aware", "resource_aware@tiers"]
    assert entries["resource_aware"] == json.loads(by_name(alone, "patterns.json"))["resource_aware"]
    assert (entries["resource_aware@tiers"]["with"], entries["resource_aware@tiers"]["without"]) == (7, 2)
    assert entries["resource_aware@tiers"]["sources"]["with"].endswith("support-triage-tiers.json")
    text = by_name(both, "EVALS.md")
    assert "| resource_aware | support/triage |" in text
    assert "| resource_aware | support/triage (tiers) |" in text
    assert by_name(both, "README.md") == by_name(alone, "README.md")  # rows and numbers: the plain ones only


def test_a_variant_with_arm_never_stands_for_the_agent(tmp_path: Path) -> None:
    write(tmp_path, "2026-11-30-support-triage.json", arm(5))
    write(tmp_path, "2026-11-30-support-triage-tiers.json", arm(9, variant="tiers"))  # the newer file
    [(path, _)] = load.newest_with_arms(tmp_path)
    assert path.name == "2026-11-30-support-triage.json"


def test_arms_of_different_variants_are_refused() -> None:
    with pytest.raises(PairError, match="different variants"):
        pattern_stats(arm(8, variant="tiers"), arm(8, pattern="retrieval"))


def test_a_without_arm_with_no_with_arm_is_listed_and_left_out_of_patterns_json(tmp_path: Path) -> None:
    root, evals, red = layout(
        tmp_path, {"2026-11-30-support-triage-without-retrieval.json": arm(5, 10, pattern="retrieval")}
    )
    want = main.expected(root, evals, red)
    assert json.loads(want[evals / "patterns.json"]) == {}
    assert "Waiting for a with arm: retrieval." in want[root / "EVALS.md"]


def test_a_mismatched_pair_fails_the_report_instead_of_printing_a_number(tmp_path: Path) -> None:
    root, evals, red = layout(
        tmp_path,
        {
            "2026-11-30-support-triage.json": arm(9, 10),
            "2026-11-30-support-triage-without-retrieval.json": arm(5, 10, pattern="retrieval", sha="c" * 64),
        },
    )
    with pytest.raises(PairError):
        main.expected(root, evals, red)
