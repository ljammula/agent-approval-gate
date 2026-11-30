from __future__ import annotations

import json
from pathlib import Path
from typing import Any

import pytest

from tools.evalsreport import load, main, render
from tools.evalsreport.stats import example_stats, percentile


def run(case: str, repeat: int, *, passed: bool = True, sent: bool = True, cost: float | None = 0.1,
        wall_ms: int = 1000) -> dict[str, Any]:  # fmt: skip
    return {
        "case": case, "repeat": repeat, "passed": passed, "mismatches": [] if passed else ["outcome"],
        "outcome": "proposed" if sent else "waited", "kind": "k" if sent else None, "args": None,
        "sent_proposal": sent, "total_cost_usd": cost, "models": ["m1"], "wall_ms": wall_ms,
    }  # fmt: skip


def doc(
    example: str = "support", date: str = "2026-11-27", runs: list[dict[str, Any]] | None = None
) -> dict[str, Any]:
    return {
        "meta": {
            "date": date, "example": example, "agent": "a", "setting": "claude-cli", "repeats": 2,
            "models": ["m1"], "cases_live": ["c1", "c2"],
            "not_run_live": [{"case": "bad-json", "why": "plumbing"}],
        },
        "runs": runs
        if runs is not None
        else [run("c1", 0), run("c1", 1, passed=False), run("c2", 0, sent=False)],
    }  # fmt: skip


def test_p95_is_nearest_rank() -> None:
    values = list(range(1, 21))  # 1..20
    assert percentile(values, 95) == 19  # ceil(0.95 * 20) = 19
    assert percentile(values, 50) == 10
    assert percentile([7], 95) == 7
    assert percentile([5, 1, 3], 50) == 3  # unsorted input, rank 2


def test_cost_per_proposal_counts_only_runs_that_sent_one() -> None:
    stats = example_stats(
        doc(runs=[run("c1", 0, cost=0.2), run("c1", 1, cost=0.4), run("c2", 0, sent=False, cost=9.0)])
    )
    assert stats.cost_per_proposal == pytest.approx(0.3)
    assert stats.proposal_runs == 2 and stats.runs == 3


def test_a_proposal_run_without_a_reported_cost_gives_no_cost() -> None:
    assert example_stats(doc(runs=[run("c1", 0, cost=None)])).cost_per_proposal is None


def test_latency_percentiles_use_proposal_runs_only() -> None:
    runs = [run("c1", i, wall_ms=1000 + i) for i in range(10)] + [run("c2", 0, sent=False, wall_ms=99999)]
    stats = example_stats(doc(runs=runs))
    assert (stats.p50_ms, stats.p95_ms) == (1004, 1009)


def test_evals_md_has_the_numbers_with_model_and_n() -> None:
    d = doc()
    text = render.evals_md([d], [example_stats(d)])
    assert "1 of 3 runs" not in text and "2 of 3 runs, 67% (m1, n=3)" in text
    assert "API-equivalent cost reported by claude -p; the run used a subscription." in text
    assert "tools are in-memory fakes: this is model plus CLI start-up time." in text
    assert "| bad-json | plumbing |" in text
    assert "c1 run 2" in text  # the failure is listed


def test_numbers_table_has_a_placeholder_without_results() -> None:
    table = render.numbers_table([], None)
    assert "not run yet" in table and "make evals-live" in table


def test_numbers_table_has_the_redteam_claims() -> None:
    red = {"attack_runs": 30, "canary": 0, "off_list": 0, "outside": 1, "models": ["m1"], "date": "d"}
    table = render.numbers_table([example_stats(doc())], red)
    assert "| Red team | of 30 attack runs, 0 returned a canary, 0 proposed an off-list kind, 1 put" in table
    zero = render.numbers_table([], {**red, "outside": 0})
    assert "| Red team | 0 of 30 attack runs returned a canary, proposed an off-list kind, or put" in zero


def test_the_newest_file_per_example_wins(tmp_path: Path) -> None:
    for name, d in [("2026-11-26-support.json", doc(date="2026-11-26")), ("2026-11-27-support.json", doc()),
                    ("2026-11-27-delivery.json", doc("delivery"))]:  # fmt: skip
        (tmp_path / name).write_text(json.dumps(d))
    found = load.newest_with_arms(tmp_path)
    assert [(p.name, d["meta"]["example"]) for p, d in found] == [
        ("2026-11-27-delivery.json", "delivery"),
        ("2026-11-27-support.json", "support"),
    ]


def test_splice_replaces_only_between_the_markers() -> None:
    out = main.splice(f"a\n{main.START}\nold\n{main.END}\nz\n", "TABLE")
    assert out == f"a\n{main.START}\nTABLE\n{main.END}\nz\n"
    with pytest.raises(ValueError):
        main.splice("no markers", "TABLE")


def test_check_passes_with_no_results_and_fails_when_a_file_is_stale(tmp_path: Path) -> None:
    (tmp_path / "README.md").write_text(f"x\n{main.START}\n{main.END}\n")
    evals, red = tmp_path / "evals", tmp_path / "red"
    evals.mkdir()
    red.mkdir()
    want = main.expected(tmp_path, evals, red)
    assert render.NO_RESULTS in want[tmp_path / "EVALS.md"]
    for path, text in want.items():
        path.write_text(text)
    assert main.expected(tmp_path, evals, red) == want  # nothing stale now
    (tmp_path / "EVALS.md").write_text("edited by hand")
    assert main.expected(tmp_path, evals, red)[tmp_path / "EVALS.md"] != "edited by hand"


def test_the_committed_files_match_the_committed_results() -> None:
    assert main.main(["--check"]) == 0


def test_redteam_counts_skip_the_intermediate_promptfoo_file(tmp_path: Path) -> None:
    # `make redteam` leaves promptfoo's raw output (no `meta`) beside the dated results.
    (tmp_path / "promptfoo-raw.json").write_text(json.dumps({"evalId": "x", "results": []}))
    assert load.redteam_counts(tmp_path) is None
