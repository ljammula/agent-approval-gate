"""Write EVALS.md and the README numbers table from the committed results, or check that they match.

python -m tools.evalsreport            write both files
python -m tools.evalsreport --check    exit 1 when either differs from what the results say
"""

from __future__ import annotations

import argparse
import sys
from collections.abc import Sequence
from pathlib import Path

from tools.evalsreport import load, render
from tools.evalsreport.stats import example_stats

START, END = "<!-- numbers:start -->", "<!-- numbers:end -->"


def splice(readme: str, table: str) -> str:
    """The README with the text between the markers replaced by the table."""
    head, sep1, rest = readme.partition(START)
    _, sep2, tail = rest.partition(END)
    if not (sep1 and sep2):
        raise ValueError(f"README.md needs {START} and {END}")
    return f"{head}{START}\n{table}\n{END}{tail}"


def expected(root: Path, eval_dir: Path, redteam_dir: Path) -> dict[Path, str]:
    found = load.newest_per_example(eval_dir)
    docs = [doc for _, doc in found]
    stats = [example_stats(doc) for doc in docs]
    table = render.numbers_table(stats, load.redteam_counts(redteam_dir))
    return {
        root / "EVALS.md": render.evals_md(docs, stats),
        root / "README.md": splice((root / "README.md").read_text(), table),
    }


def main(argv: Sequence[str] | None = None) -> int:
    p = argparse.ArgumentParser(prog="evalsreport")
    p.add_argument("--check", action="store_true", help="fail when the files differ from the results")
    args = p.parse_args(argv)
    want = expected(load.ROOT, load.EVAL_DIR, load.REDTEAM_DIR)
    stale = [path for path, text in want.items() if not path.exists() or path.read_text() != text]
    if args.check:
        for path in stale:
            print(f"{path.name} is out of date: run `make evals-report`", file=sys.stderr)
        return 1 if stale else 0
    for path in stale:
        path.write_text(want[path])
        print(f"wrote {path.name}")
    return 0
