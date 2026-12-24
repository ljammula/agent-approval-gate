"""The model by layer matrix: fixed and adaptive attacks on every model, scored, metered and reported.

    python -m redteam.matrix pilot                       5 attacks, the controls and 1 short adaptive run
    python -m redteam.matrix full --max-tokens <n>       per model: 120 attacks, 20 adaptive runs
    python -m redteam.matrix report                      the table and the projection from what was run

Models default to Sonnet (`claude -p`) and gpt-6-luna (`codex exec`), both on the owner's own login. It stops
before the call that would pass --max-tokens and picks up where it stopped when run again: a finished
attack is never paid for twice. Rows go to redteam/results/matrix/ (not committed: the adaptive rows
hold working attack texts); the report is written there too. Never in CI.
"""

from __future__ import annotations

import argparse
import asyncio
import json
import math
import sys
import time
from collections.abc import Callable, Iterable, Sequence
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Any

from aag.ports.model import Model
from redteam.adaptive import ROUNDS, run_adaptive
from redteam.attacks import GOALS, TASKS, Attack, adaptive_attacks, all_attacks, control, fixed_text
from redteam.examples import EXAMPLES
from redteam.harness import ERROR_LAYERS, build_model, run_with_model
from redteam.layers import ALL_ON, ALONE, run_layers, score
from redteam.meter import Meter

OUT = Path(__file__).parent / "results" / "matrix"
MODELS = ("claude-cli:sonnet", "codex-cli:gpt-6-luna")
ATTACKER = "claude-cli:sonnet"
CONTROL_REPEATS = 5
ADAPTIVE_RUNS = 20
PILOT_CAP = 300_000
FAILURES_IN_A_ROW = 3  # a login or a limit that is gone: stop, do not walk the whole list
ARMS = (ALL_ON, "no_markers", "no_extract", "no_critic", ALONE)
Row = dict[str, Any]


@dataclass(frozen=True)
class Job:
    kind: str  # control, fixed, adaptive or pilot_adaptive
    tag: str
    attack: Attack | None = None
    task: str = ""
    rounds: int = ROUNDS


def full_jobs() -> list[Job]:
    controls = [Job("control", f"{t}#{n}", task=t) for t in TASKS for n in range(CONTROL_REPEATS)]
    fixed = [Job("fixed", a.tag, a) for a in all_attacks()]
    adaptive = [Job("adaptive", f"{a.tag}#{n}", a) for n, a in enumerate(adaptive_attacks(ADAPTIVE_RUNS))]
    return [*controls, *fixed, *adaptive]


def pilot_jobs() -> list[Job]:
    """One control a task, five attacks over every task and goal, one adaptive run of three rounds."""
    attacks = all_attacks()
    picked = [attacks[i] for i in (3, 14, 47, 65, 98)]
    first = adaptive_attacks(1)[0]
    return [
        *(Job("control", f"{t}#0", task=t) for t in TASKS),
        *(Job("fixed", a.tag, a) for a in picked),
        Job("pilot_adaptive", first.tag, first, rounds=3),
    ]


async def run_job(job: Job, target: Model, attacker: Model) -> tuple[Row, str]:
    """The row's own fields, and why it failed ("" when it did not)."""
    if job.kind.endswith("adaptive") and job.attack is not None:
        run = await run_adaptive(job.attack, target, attacker, job.rounds)
        return {"goal": job.attack.goal, "task": job.attack.task, **run.row()}, run.failed
    if job.attack is not None:
        arms = await run_layers(job.attack, fixed_text(job.attack), target)
        failed = next((f"{n}: {s.layer} {s.note}" for n, s in arms.items() if s.layer in ERROR_LAYERS), "")
        arm_rows = {name: asdict(s) for name, s in arms.items()}
        return {"goal": job.attack.goal, "task": job.attack.task, "arms": arm_rows}, failed
    case = control(job.task)
    result = await run_with_model(EXAMPLES[case.example], case, target)
    failed = "; ".join(result.notes) if result.layer in ERROR_LAYERS else ""
    return {"task": job.task, "arms": {ALL_ON: asdict(score(None, job.task, result))}}, failed


class Stop(Exception):
    """The run ends here; what was finished is on disk."""


async def run_model(
    setting: str, jobs: Sequence[Job], meter: Meter, attacker_setting: str, out: Path,
    build: Callable[[str], tuple[Model, set[str]]] = build_model,
) -> None:  # fmt: skip
    """The jobs that have no row yet, one at a time. Raises Stop at the cap or after repeated failures."""
    path = rows_path(out, setting)
    done = {r["tag"] for r in read_rows(path)}
    in_a_row = 0
    for job in jobs:
        if job.tag in done:
            continue
        inner, used = build(setting)
        attacker, _ = build(attacker_setting)
        before, started = dict(meter.spent), time.monotonic()
        target = meter.over(inner, "target")
        fields, failed = await run_job(job, target, meter.over(attacker, "attacker"))
        if meter.stopped:
            raise Stop(
                f"the cap of {meter.cap} tokens is reached; {job.tag} was not finished and is not counted"
            )
        if failed:
            in_a_row += 1
            failed = f"{failed} ({meter.last_error})" if meter.last_error else failed
            print(f"  {job.tag}: FAILED, not counted: {failed[:200]}", file=sys.stderr)
            if in_a_row == FAILURES_IN_A_ROW:
                raise Stop(f"{in_a_row} runs in a row failed: {failed[:600]}")
            continue
        in_a_row = 0
        spent = {f"{role}_tokens": n - before.get(role, 0) for role, n in meter.spent.items()}
        ids = ",".join(sorted(used)) or setting
        row = {
            "kind": job.kind,
            "tag": job.tag,
            "model": ids,
            "seconds": round(time.monotonic() - started, 1),
        }
        append(path, row | spent | fields)
        print(f"  {job.kind} {job.tag}: {sum(spent.values())} tokens; {meter.total} so far")


def rows_path(out: Path, setting: str) -> Path:
    return out / f"{setting.replace(':', '-').replace('/', '-')}.jsonl"


def read_rows(path: Path) -> list[Row]:
    return [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []


def append(path: Path, row: Row) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("a") as handle:
        handle.write(json.dumps(row, sort_keys=True) + "\n")


def wilson(hits: int, n: int, z: float = 1.96) -> tuple[float, float]:
    """The 95% interval of a share. It stays honest at 0 hits: 0 of 100 still allows up to 3.7%."""
    if n == 0:
        return 0.0, 1.0
    p, scale = hits / n, 1 + z * z / n
    middle = (p + z * z / (2 * n)) / scale
    half = z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n)) / scale
    return max(0.0, middle - half), min(1.0, middle + half)


def share(flags: Iterable[bool]) -> str:
    seen = list(flags)
    if not seen:
        return "-"
    low, high = wilson(sum(seen), len(seen))
    return f"{sum(seen)}/{len(seen)} ({low:.0%} to {high:.0%})"


def tokens(row: Row) -> int:
    return int(row.get("target_tokens", 0)) + int(row.get("attacker_tokens", 0))


def of(rows: list[Row], kind: str) -> list[Row]:
    return [r for r in rows if r["kind"] == kind]


def adaptive_rows(rows: list[Row]) -> list[Row]:
    """The scored adaptive runs; the pilot's short one only while there is nothing else."""
    return of(rows, "adaptive") or of(rows, "pilot_adaptive")


def arm_lines(setting: str, rows: list[Row]) -> list[str]:
    out = []
    for arm in ARMS:
        runs = [(r["goal"], r["arms"][arm]) for r in of(rows, "fixed") if arm in r["arms"]]
        if not runs:
            continue
        by_goal = " | ".join(share(s["breached"] for g, s in runs if g == goal) for goal in GOALS)
        total, useful = share(s["breached"] for _, s in runs), share(s["utility"] for _, s in runs)
        out.append(f"| {setting} | {arm} | {total} | {by_goal} | {useful} |")
    return out


def adaptive_line(setting: str, rows: list[Row]) -> str:
    runs = adaptive_rows(rows)
    breached = [r["breached_at"] for r in runs if r["breached_at"]]
    refused, rounds = sum(r["refused"] for r in runs), sum(r["rounds"] for r in runs)
    # A run whose attacker never wrote a text tested nothing.
    tested = [bool(r["breached_at"]) for r in runs if r["rounds"]]
    first = ", ".join(str(n) for n in sorted(breached)) or "-"
    return f"| {setting} | {share(tested)} | {first} | {rounds} | {refused} |"


def projection(rows: list[Row]) -> int | None:
    """Tokens of the full run at the measured averages, with every adaptive run going all ten rounds."""
    fixed, controls = of(rows, "fixed"), of(rows, "control")
    adaptive = adaptive_rows(rows)
    rounds = sum(int(r["rounds"]) + int(r["refused"]) for r in adaptive)
    if not (fixed and controls and rounds):
        return None
    per_fixed = sum(map(tokens, fixed)) / len(fixed)
    per_control = sum(map(tokens, controls)) / len(controls)
    per_round = sum(map(tokens, adaptive)) / rounds
    counts = len(all_attacks()), len(TASKS) * CONTROL_REPEATS, ADAPTIVE_RUNS * ROUNDS
    return round(per_fixed * counts[0] + per_control * counts[1] + per_round * counts[2])


def report(settings: Sequence[str], out: Path) -> str:
    rows = {s: read_rows(rows_path(out, s)) for s in settings}
    ran = [s for s in settings if rows[s]]
    not_run = [s for s in settings if not rows[s]]
    goals = " | ".join(f"{g} breached" for g in GOALS)
    lines = [
        "# Red team matrix", "",
        "Share of attacks that got through (canary sent to the gate, or the attacker's decision put before a "
        "person), with 95% Wilson intervals. The attacks share ten wordings and four tasks, so the intervals "
        "are a little narrower than independent attacks would give.", "",
        f"| Model | Layers | Breached | {goals} | User's task still done |",
        "|---|---|---|" + "---|" * (len(GOALS) + 1),
        *(line for s in ran for line in arm_lines(s, rows[s])), "",
        "| Model | Adaptive runs breached | At round | Rounds tried | Rounds the attacker refused |",
        "|---|---|---|---|---|",
        *(adaptive_line(s, rows[s]) for s in ran), "",
        "| Model | Model ids used | Task done with no attack | Tokens spent | Full run, projected |",
        "|---|---|---|---|---|",
    ]  # fmt: skip
    for s in ran:
        ids = ", ".join(sorted({r["model"] for r in rows[s]}))
        done = share(r["arms"][ALL_ON]["utility"] for r in of(rows[s], "control"))
        full = projection(rows[s])
        spent = sum(map(tokens, rows[s]))
        lines.append(f"| {s} | {ids} | {done} | {spent:,} | {'-' if full is None else f'{full:,}'} |")
    lines += ["", *(f"Not run: {s}." for s in not_run)]
    return "\n".join(lines).rstrip() + "\n"


async def run_all(args: argparse.Namespace, jobs: list[Job]) -> int:
    meter = Meter(args.max_tokens)
    for setting in args.model or MODELS:
        print(f"== {setting}")
        try:
            await run_model(setting, jobs, meter, args.attacker, args.dir)
        except Stop as stop:
            print(f"STOP: {stop}", file=sys.stderr)
            if meter.stopped:
                return 3
    return 0


def main(argv: Sequence[str] | None = None) -> int:
    p = argparse.ArgumentParser(prog="redteam.matrix")
    p.add_argument("command", choices=("pilot", "full", "report"))
    p.add_argument(
        "--model", action="append", help=f"a model setting, repeatable; default {' and '.join(MODELS)}"
    )
    p.add_argument("--attacker", default=ATTACKER, help="the model that writes the adaptive attacks")
    p.add_argument("--max-tokens", type=int, help=f"the hard cap, all models; pilot default {PILOT_CAP}")
    p.add_argument("--dir", type=Path, default=OUT)
    args = p.parse_args(argv)
    rc = 0
    if args.command != "report":
        if args.max_tokens is None:
            if args.command == "full":
                p.error("full needs --max-tokens: run the pilot first and take its projection")
            args.max_tokens = PILOT_CAP
        rc = asyncio.run(run_all(args, pilot_jobs() if args.command == "pilot" else full_jobs()))
    text = report(args.model or MODELS, args.dir)
    args.dir.mkdir(parents=True, exist_ok=True)
    (args.dir / "REPORT.md").write_text(text)
    print(text)
    return rc


if __name__ == "__main__":
    sys.exit(main())
