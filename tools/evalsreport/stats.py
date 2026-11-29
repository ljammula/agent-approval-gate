"""Numbers over live eval runs: pass rate, per-case counts, cost per proposal, latency percentiles, and
the with/without verdict of a pattern."""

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
    agent: str = ""
    label: str = ""  # what the tables call it: the example, or example/agent when an example has several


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
        agent=meta.get("agent", ""),
    )


class PairError(ValueError):
    """Two result files that cannot be compared: a number from them would not mean what it says."""


WIN_FLOOR = 2  # passes of difference, at least, for a win or a loss on the passes alone
WIN_SHARE_DENOMINATOR = 10  # or one tenth of n, when larger
COST_MARGIN = 0.10  # when the passes tie, a cost more than this much apart decides


@dataclass(frozen=True)
class PatternStats:
    pattern: str
    example: str
    agent: str
    models: list[str]
    variant: str | None
    n: int
    pass_with: int
    pass_without: int
    cost_with: float | None  # mean per task; None when any run reported none
    cost_without: float | None
    p95_with_ms: int
    p95_without_ms: int
    cases: list[str]
    verdict: str  # win, loss or tie
    decided_by: str  # passes, cost, none or opposed: what made the verdict
    ceiling: bool  # both arms passed every run: the probes had no case where the pattern could help


def decide(
    n: int, pass_with: int, pass_without: int, cost_with: float | None, cost_without: float | None
) -> tuple[str, str]:
    """The verdict and what decided it. Win when with passes at least max(2, 10% of n) more than without,
    loss when that many fewer (decided by "passes"). Otherwise cost decides: a loss above 1.10 times the
    baseline's, a win below 0.90 times (decided by "cost"); unknown costs, or costs within the margin,
    tie ("none"). Cost never overrules the passes: when d is not 0 and cost points the other way, the
    verdict is a tie ("opposed")."""
    d = pass_with - pass_without
    if abs(d) >= WIN_FLOOR and abs(d) * WIN_SHARE_DENOMINATOR >= n:  # integers: 10% of n without float error
        return ("win" if d > 0 else "loss"), "passes"
    if cost_with is None or cost_without is None:
        return "tie", "none"
    by_cost = "tie"
    if cost_with > (1 + COST_MARGIN) * cost_without:
        by_cost = "loss"
    elif cost_with < (1 - COST_MARGIN) * cost_without:
        by_cost = "win"
    if (d > 0 and by_cost == "loss") or (d < 0 and by_cost == "win"):
        return "tie", "opposed"
    return by_cost, "none" if by_cost == "tie" else "cost"


def verdict(
    n: int, pass_with: int, pass_without: int, cost_with: float | None, cost_without: float | None
) -> str:
    """The verdict alone: win, loss or tie; see decide."""
    return decide(n, pass_with, pass_without, cost_with, cost_without)[0]


def decision_passed(run: Run) -> bool:
    """A run's pass on the decision alone; a file from before live.v2 has only the strict pass."""
    return bool(run.get("decision_passed", run["passed"]))


def mean_cost(runs: list[Run]) -> float | None:
    costs = [r.get("total_cost_usd") for r in runs]
    if not costs or any(c is None for c in costs):
        return None
    return round(sum(float(c) for c in costs if c is not None) / len(costs), 6)


def check_pair(with_doc: dict[str, Any], without_doc: dict[str, Any]) -> str:
    """The pattern id of a pair, or a PairError naming why the two files cannot be compared."""
    w, wo = with_doc["meta"], without_doc["meta"]
    pattern = wo.get("without")
    if pattern is None or w.get("without") is not None:
        raise PairError("a pair is one with arm and one without arm")
    if (w["example"], w["agent"]) != (wo["example"], wo["agent"]):
        raise PairError(f"{pattern}: the arms are of different agents")
    if w.get("variant") != wo.get("variant"):
        raise PairError(
            f"{pattern}: the arms are of different variants: {w.get('variant')}, {wo.get('variant')}"
        )
    if not w.get("cases_sha256") or w.get("cases_sha256") != wo.get("cases_sha256"):
        raise PairError(f"{pattern}: the arms ran different case files (cases_sha256)")
    if w.get("judge") != wo.get("judge"):
        raise PairError(
            f"{pattern}: the arms were judged differently: {w.get('judge')} and {wo.get('judge')}"
        )
    if "live.v2" in (w.get("schema"), wo.get("schema")) and (
        not w.get("spec_sha256") or w.get("spec_sha256") != wo.get("spec_sha256")
    ):
        raise PairError(f"{pattern}: the arms ran different specs or prompts (spec_sha256)")
    if w.get("setting") and wo.get("setting"):
        # The model setting (AAG_MODEL) is what the pair varies on purpose: an arm of `resource_aware` with
        # its tiers runs more than one model, so the models seen cannot be required equal.
        if w["setting"] != wo["setting"]:
            raise PairError(f"{pattern}: the arms ran different settings: {w['setting']} and {wo['setting']}")
    elif not w.get("models") or w.get("models") != wo.get("models"):
        raise PairError(f"{pattern}: the arms ran different models: {w.get('models')} and {wo.get('models')}")
    return str(pattern)


def common_runs(
    with_doc: dict[str, Any], without_doc: dict[str, Any], pattern: str
) -> tuple[list[Run], list[Run], list[str]]:
    """Each arm's runs of the cases both ran; every such case has the same number of runs in both."""
    by_arm: list[dict[str, list[Run]]] = [{}, {}]
    for arm, d in zip(by_arm, (with_doc, without_doc), strict=True):
        for r in d["runs"]:
            arm.setdefault(r["case"], []).append(r)
    extra = sorted(set(by_arm[1]) - set(by_arm[0]))
    if extra:
        raise PairError(f"{pattern}: the without arm ran cases the with arm lacks: {', '.join(extra)}")
    names = sorted(set(by_arm[0]) & set(by_arm[1]))
    if not names:
        raise PairError(f"{pattern}: the arms have no case in common")
    for name in names:
        if len(by_arm[0][name]) != len(by_arm[1][name]):
            raise PairError(
                f"{pattern}: {name} has {len(by_arm[0][name])} runs with and {len(by_arm[1][name])} without"
            )
    return [r for n in names for r in by_arm[0][n]], [r for n in names for r in by_arm[1][n]], names


def pattern_stats(with_doc: dict[str, Any], without_doc: dict[str, Any]) -> PatternStats:
    """One pattern's numbers over the cases both arms ran: decision passes, mean cost per task, p95 wall per
    task and the verdict. A pair of files that ran different case files or models is refused."""
    pattern = check_pair(with_doc, without_doc)
    runs_with, runs_without, names = common_runs(with_doc, without_doc, pattern)
    pass_with = sum(1 for r in runs_with if decision_passed(r))
    pass_without = sum(1 for r in runs_without if decision_passed(r))
    cost_with, cost_without = mean_cost(runs_with), mean_cost(runs_without)
    n = len(runs_with)
    result, decided_by = decide(n, pass_with, pass_without, cost_with, cost_without)
    return PatternStats(
        pattern=pattern, example=with_doc["meta"]["example"], agent=with_doc["meta"]["agent"],
        models=list(with_doc["meta"]["models"]),
        variant=with_doc["meta"].get("variant"), n=n, pass_with=pass_with, pass_without=pass_without,
        cost_with=cost_with, cost_without=cost_without,
        p95_with_ms=percentile([int(r["wall_ms"]) for r in runs_with], 95),
        p95_without_ms=percentile([int(r["wall_ms"]) for r in runs_without], 95),
        cases=names, verdict=result, decided_by=decided_by, ceiling=pass_with == n and pass_without == n,
    )  # fmt: skip
