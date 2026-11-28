"""Numbers over live eval runs: pass rate, per-case counts, cost per proposal, latency percentiles."""

from __future__ import annotations

import math
from collections import Counter
from dataclasses import dataclass
from typing import Any

Run = dict[str, Any]


def percentile(values: list[int], p: int) -> int:
    """Nearest rank: the value at rank ceil(p/100 * n) of the sorted values."""
    if not values:
        raise ValueError("no values")
    ordered = sorted(values)
    return ordered[max(1, math.ceil(p / 100 * len(ordered))) - 1]


@dataclass(frozen=True)
class CaseStats:
    case: str
    runs: int
    passed: int
    proposals: int
    outcomes: str


@dataclass(frozen=True)
class ExampleStats:
    example: str
    date: str
    models: list[str]
    runs: int
    passed: int
    cases: list[CaseStats]
    proposal_runs: int
    cost_per_proposal: float | None  # None: no proposal run, or one with no reported cost
    p50_ms: int | None
    p95_ms: int | None
    failures: list[Run]


def case_stats(runs: list[Run]) -> list[CaseStats]:
    by_case: dict[str, list[Run]] = {}
    for run in runs:
        by_case.setdefault(run["case"], []).append(run)
    return [
        CaseStats(
            case=name,
            runs=len(rs),
            passed=sum(1 for r in rs if r["passed"]),
            proposals=sum(1 for r in rs if r["sent_proposal"]),
            outcomes=", ".join(f"{k} {v}" for k, v in sorted(Counter(r["outcome"] for r in rs).items())),
        )
        for name, rs in by_case.items()
    ]


def cost_per_proposal(proposal_runs: list[Run]) -> float | None:
    costs = [r.get("total_cost_usd") for r in proposal_runs]
    known = [c for c in costs if c is not None]
    if not costs or len(known) != len(costs):
        return None
    return float(sum(known) / len(known))


def example_stats(doc: dict[str, Any]) -> ExampleStats:
    meta, runs = doc["meta"], doc["runs"]
    proposal_runs = [r for r in runs if r["sent_proposal"]]
    times = [int(r["wall_ms"]) for r in proposal_runs]
    return ExampleStats(
        example=meta["example"],
        date=meta["date"],
        models=list(meta.get("models") or []),
        runs=len(runs),
        passed=sum(1 for r in runs if r["passed"]),
        cases=case_stats(runs),
        proposal_runs=len(proposal_runs),
        cost_per_proposal=cost_per_proposal(proposal_runs),
        p50_ms=percentile(times, 50) if times else None,
        p95_ms=percentile(times, 95) if times else None,
        failures=[r for r in runs if not r["passed"]],
    )
