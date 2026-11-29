"""Run the with/without matrix of evals/matrix.yaml on a live model, or print the plan.

python -m tools.evalsmatrix --dry-run            print the planned runs and the estimated `claude -p` calls
python -m tools.evalsmatrix                      run every with arm and every without arm
python -m tools.evalsmatrix --pattern reasoning  only that pattern's without arm (--with: and the with arm)

Each arm is its own file, so a failed arm is rerun alone. A run whose pass rate is under 100% is normal
(exit 1 of `aag eval`); only a command that wrote no file is a failure.
"""

from __future__ import annotations

import argparse
import subprocess
import sys
from collections.abc import Callable, Sequence
from datetime import UTC, datetime

from tools.evalsmatrix import matrix

Runner = Callable[[list[str]], int]


def execute(argv: list[str]) -> int:
    return subprocess.run(argv, cwd=matrix.ROOT, check=False).returncode


def run_all(runs: list[matrix.Run], runner: Runner) -> int:
    """Every run, one at a time; the exit status is 1 when any run wrote no fresh result file. The file is
    deleted first, so one left by an earlier run of the day is never taken for this run's."""
    failed = 0
    for i, run in enumerate(runs, 1):
        print(f"[{i}/{len(runs)}] {matrix.describe(run)}", flush=True)
        run.out.unlink(missing_ok=True)
        code = runner(matrix.command(run))
        if code not in (0, 1) or not run.out.exists():
            print(f"FAILED (exit {code}): {run.out.name}", file=sys.stderr)
            failed += 1
    return min(failed, 1)


def main(argv: Sequence[str] | None = None, runner: Runner = execute) -> int:
    p = argparse.ArgumentParser(prog="evalsmatrix")
    p.add_argument(
        "--dry-run", action="store_true", help="print the plan and the estimated calls, run nothing"
    )
    p.add_argument("--repeats", type=int, help="runs per case for every agent (default: the matrix)")
    p.add_argument("--pattern", action="append", help="only this pattern's without arm (repeatable)")
    p.add_argument(
        "--with", action="store_true", dest="with_arm", help="with --pattern: also rerun the full with arm"
    )
    p.add_argument("--date", default=datetime.now(UTC).date().isoformat(), help="the date in file names")
    args = p.parse_args(argv)
    try:
        runs = matrix.plan(
            matrix.load(),
            args.date,
            repeats=args.repeats,
            only=set(args.pattern or []) or None,
            with_arm=args.with_arm,
        )
    except ValueError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2
    if not runs:
        print("error: no run matches", file=sys.stderr)
        return 2
    total = matrix.summary(runs)
    if args.dry_run:
        print("\n".join(f"{matrix.describe(r)} -> {r.out.relative_to(matrix.ROOT)}" for r in runs))
        print(f"{total['runs']} runs, an upper bound of {total['calls']} claude -p calls (nothing was run)")
        return 0
    return run_all(runs, runner)
