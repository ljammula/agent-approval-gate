"""Why a verdict is what it is: decided_by, ceiling and the labels built from them."""

from __future__ import annotations

import json
from pathlib import Path

from tools.evalsreport import main, render
from tools.evalsreport.stats import decide, pattern_stats
from tools.evalsreport.tests.test_patterns import arm, layout

NOTE = "(both arms passed every run; the probes had no case where the pattern could help)"


def test_decided_by_names_what_made_the_verdict() -> None:
    assert decide(10, 9, 5, 5.0, 0.1) == ("win", "passes")
    assert decide(10, 5, 9, 0.01, 0.1) == ("loss", "passes")
    assert decide(10, 8, 8, 0.08, 0.10) == ("win", "cost")
    assert decide(10, 8, 8, 0.12, 0.10) == ("loss", "cost")
    assert decide(30, 11, 10, 0.05, 0.1) == ("win", "cost")  # a pass lead under the bar that cost agrees with
    assert decide(10, 8, 8, 0.105, 0.10) == ("tie", "none")
    assert decide(10, 8, 8, None, 0.10) == ("tie", "none")
    assert decide(30, 10, 9, 0.2, 0.1) == ("tie", "opposed")
    assert decide(30, 9, 10, 0.05, 0.1) == ("tie", "opposed")


def test_the_ceiling_is_both_arms_passing_every_run() -> None:
    assert pattern_stats(arm(10), arm(10, pattern="retrieval")).ceiling is True
    assert pattern_stats(arm(10), arm(9, pattern="retrieval")).ceiling is False
    assert pattern_stats(arm(9), arm(10, pattern="retrieval")).ceiling is False


def label_of(with_pass: int, without_pass: int, cost_with: float, cost_without: float) -> str:
    with_arm = arm(with_pass, cost=cost_with)
    s = pattern_stats(with_arm, arm(without_pass, pattern="retrieval", cost=cost_without))
    return render.verdict_label(s)


def test_each_verdict_renders_its_reason() -> None:
    assert label_of(8, 8, 0.05, 0.1) == "win: same decisions, lower cost"
    assert label_of(5, 9, 0.1, 0.1) == "loss: worse decisions"
    assert label_of(8, 8, 0.2, 0.1) == "loss: no gain, higher cost"
    assert label_of(9, 5, 0.1, 0.1) == "win"
    assert label_of(8, 8, 0.1, 0.1) == "tie"


def test_a_ceiling_label_says_the_probes_could_not_show_a_gain() -> None:
    assert label_of(10, 10, 0.1, 0.1) == f"tie {NOTE}"
    assert label_of(10, 10, 0.05, 0.1) == f"win: same decisions, lower cost {NOTE}"
    assert NOTE not in label_of(8, 8, 0.1, 0.1)


def test_patterns_json_and_the_tables_carry_the_reason(tmp_path: Path) -> None:
    root, evals, red = layout(
        tmp_path,
        {
            "2026-11-30-support-triage.json": arm(10, 10, cost=0.05),
            "2026-11-30-support-triage-without-retrieval.json": arm(10, 10, pattern="retrieval", cost=0.1),
        },
    )
    want = main.expected(root, evals, red)
    entry = json.loads(want[evals / "patterns.json"])["retrieval"]
    assert entry["decided_by"] == "cost" and entry["ceiling"] is True
    assert f"win: same decisions, lower cost {NOTE}" in want[root / "EVALS.md"]
    assert "| Patterns measured with and without | 1 win |" in want[root / "README.md"]
    assert render.LABEL_NOTE in want[root / "EVALS.md"]
