"""Write EVALS.md and the README numbers table from the committed results, or check that they match.

python -m tools.evalsreport            write EVALS.md, the README numbers and evals/results/patterns.json
python -m tools.evalsreport --check    exit 1 when one differs from what the results say
"""

from __future__ import annotations

import argparse
import dataclasses
import json
import sys
from collections.abc import Sequence
from pathlib import Path

from tools.evalsreport import load, render
from tools.evalsreport.stats import ExampleStats, PairError, PatternStats, example_stats, pattern_stats

START, END = "<!-- numbers:start -->", "<!-- numbers:end -->"


def splice(readme: str, table: str) -> str:
    """The README with the text between the markers replaced by the table."""
    head, sep1, rest = readme.partition(START)
    _, sep2, tail = rest.partition(END)
    if not (sep1 and sep2):
        raise ValueError(f"README.md needs {START} and {END}")
    return f"{head}{START}\n{table}\n{END}{tail}"


def labelled(stats: list[ExampleStats]) -> list[ExampleStats]:
    """The stats with a table label: the example, or example/agent when an example has several agents."""
    agents_of: dict[str, int] = {}
    for s in stats:
        agents_of[s.example] = agents_of.get(s.example, 0) + 1
    return [
        dataclasses.replace(s, label=s.example if agents_of[s.example] == 1 else f"{s.example}/{s.agent}")
        for s in stats
    ]


Measured = tuple[PatternStats, load.Pair]


def pattern_results(eval_dir: Path) -> tuple[list[Measured], list[str]]:
    """The stats of every pair, and the patterns whose without arm has no with arm. A pair that cannot be
    compared raises PairError; so does one pattern measured on two agents, since patterns.json is keyed by
    pattern."""
    measured: list[Measured] = []
    unpaired: list[str] = []
    for pair in load.pairs(eval_dir):
        if pair.with_arm is None:
            unpaired.append(entry_key(pair.pattern, pair.variant))
            continue
        if measured and entry_key(measured[-1][0].pattern, measured[-1][0].variant) == entry_key(
            pair.pattern, pair.variant
        ):  # pairs are ordered by pattern, then variant
            raise PairError(f"{pair.pattern}: measured on two agents; the matrix has one agent per pattern")
        measured.append((pattern_stats(pair.with_arm[1], pair.without[1]), pair))
    return measured, unpaired


def entry_key(pattern: str, variant: str | None) -> str:
    """The key of a pair in patterns.json: the pattern, or `<pattern>@<variant>` for a variant's pair, so a
    variant never collides with the plain pair."""
    return pattern if variant is None else f"{pattern}@{variant}"


def patterns_json(root: Path, measured: list[Measured]) -> str:
    """evals/results/patterns.json: one entry per pattern, the shape tools/learnpage reads."""
    out: dict[str, object] = {}
    for p, pair in measured:
        assert pair.with_arm is not None
        out[entry_key(p.pattern, p.variant)] = {
            "metric": "decision passes", "with": p.pass_with, "without": p.pass_without, "better": "higher",
            "n": p.n, "verdict": p.verdict, "decided_by": p.decided_by, "ceiling": p.ceiling,
            "cost_with": p.cost_with, "cost_without": p.cost_without,
            "p95_with_ms": p.p95_with_ms, "p95_without_ms": p.p95_without_ms, "cases": p.cases,
            "sources": {
                "with": pair.with_arm[0].relative_to(root).as_posix(),
                "without": pair.without[0].relative_to(root).as_posix(),
            },
        }  # fmt: skip
    return json.dumps(out, indent=2, sort_keys=True) + "\n"


def expected(root: Path, eval_dir: Path, redteam_dir: Path) -> dict[Path, str]:
    docs = [doc for _, doc in load.newest_with_arms(eval_dir)]
    stats = labelled([example_stats(doc) for doc in docs])
    measured, unpaired = pattern_results(eval_dir)
    rows = [p for p, _ in measured]
    table = render.numbers_table(stats, load.redteam_counts(redteam_dir), rows)
    return {
        root / "EVALS.md": render.evals_md(docs, stats, rows, unpaired),
        root / "README.md": splice((root / "README.md").read_text(), table),
        eval_dir / load.PATTERNS_FILE: patterns_json(root, measured),
    }


def main(argv: Sequence[str] | None = None) -> int:
    p = argparse.ArgumentParser(prog="evalsreport")
    p.add_argument("--check", action="store_true", help="fail when the files differ from the results")
    args = p.parse_args(argv)
    try:
        want = expected(load.ROOT, load.EVAL_DIR, load.REDTEAM_DIR)
    except PairError as exc:
        print(f"cannot compare: {exc}", file=sys.stderr)
        return 2
    stale = [path for path, text in want.items() if not path.exists() or path.read_text() != text]
    if args.check:
        for path in stale:
            print(f"{path.name} is out of date: run `make evals-report`", file=sys.stderr)
        return 1 if stale else 0
    for path in stale:
        path.write_text(want[path])
        print(f"wrote {path.name}")
    return 0
