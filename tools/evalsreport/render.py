"""EVALS.md and the README numbers table, as text."""

from __future__ import annotations

from collections import Counter
from collections.abc import Sequence
from typing import Any

from tools.evalsreport.stats import CaseStats, ExampleStats, PatternStats

NO_RESULTS = "No live eval results are committed yet. Run `make evals-live`, then `make evals-report`."
COST_NOTE = "API-equivalent cost reported by claude -p; the run used a subscription."
LATENCY_NOTE = "tools are in-memory fakes: this is model plus CLI start-up time."


def pct(part: int, whole: int) -> str:
    return f"{100 * part / whole:.0f}%" if whole else "n/a"


def usd(value: float | None) -> str:
    return f"${value:.4f}" if value is not None else "n/a"


def seconds(ms: int | None) -> str:
    return f"{ms / 1000:.1f} s" if ms is not None else "n/a"


def name_of(stats: ExampleStats) -> str:
    return stats.label or stats.example


def model_label(stats: ExampleStats) -> str:
    return ", ".join(stats.models) or "unknown model"


def case_table(cases: list[CaseStats]) -> list[str]:
    rows = ["| Case | Runs | Passed | Proposals sent | Outcomes |", "|---|---|---|---|---|"]
    rows += [f"| {c.case} | {c.runs} | {c.passed} | {c.proposals} | {c.outcomes} |" for c in cases]
    return rows


def failure_lines(stats: ExampleStats) -> list[str]:
    if not stats.failures:
        return ["None."]
    return [
        f"- {r['case']} run {r['repeat'] + 1}: {r['outcome']}; " + "; ".join(r["mismatches"])
        for r in stats.failures
    ]


def example_section(stats: ExampleStats, doc: dict[str, Any]) -> list[str]:
    meta = doc["meta"]
    n = f"n={stats.runs}"
    skipped = [f"| {s['case']} | {s['why']} |" for s in meta.get("not_run_live", [])]
    return [
        f"## {name_of(stats)}",
        "",
        f"Agent {meta['agent']}; model {model_label(stats)}; run {stats.date}; "
        f"{meta['repeats']} repeats of {len(meta['cases_live'])} cases ({n}).",
        "",
        f"- Pass rate: {stats.passed} of {stats.runs} runs, {pct(stats.passed, stats.runs)} "
        f"({model_label(stats)}, {n}).",
        f"- Cost per proposal: {usd(stats.cost_per_proposal)} over {stats.proposal_runs} runs that "
        f"sent a proposal ({model_label(stats)}). {COST_NOTE}",
        f"- Latency of runs that sent a proposal: p50 {seconds(stats.p50_ms)}, p95 {seconds(stats.p95_ms)} "
        f"(nearest rank, n={stats.proposal_runs}, {model_label(stats)}). Note: {LATENCY_NOTE}",
        "",
        *case_table(stats.cases),
        "",
        "### Not run live",
        "",
        *(["| Case | Why |", "|---|---|", *skipped] if skipped else ["None."]),
        "",
        "### Failures",
        "",
        "A failure is listed as it happened; no run is retried.",
        "",
        *failure_lines(stats),
        "",
    ]


VERDICT_RULE = (
    "Let d = decision passes with the pattern minus without it, over the same cases and the same n. A win "
    "is d at least max(2, 10% of n); a loss is d at most minus that. Otherwise cost decides: a loss when "
    "the mean cost per task with the pattern is more than 1.10 times the baseline's, a win when it is less "
    "than 0.90 times, else a tie; but cost only decides when d is 0 or points the same way as d, so a "
    "smaller pass difference that cost opposes is a tie. A cost that is unknown (any run without one) "
    "cannot decide, so the result is a tie."
)
PATTERN_NOTES = [
    "`resource_aware` off drops both the token cap and the per-step tiers, so every step runs on the spec's "
    "default tier. On a plain `claude-cli` row both tiers are the same model, so the row measures the cap "
    "only. The `(tiers)` row runs small steps on one model and large steps on another, so its baseline "
    "runs every step on the small model.",
    "`parallelization`: the tools are in-memory fakes, so both arms take the same time and the same "
    "decisions; a tie is the expected result, not evidence the pattern does nothing against real tools.",
    "The token cap and the step cap are judged by cost and by cap escalations on ordinary inputs "
    "(expected 0), not by pass rate.",
]
LABEL_NOTE = (
    "The verdict column says why: a win or loss on the passes, or on cost with the passes level, and a note "
    "when both arms passed every run, since then the probes had no case where the pattern could help."
)
CEILING_NOTE = "(both arms passed every run; the probes had no case where the pattern could help)"
LABELS = {
    ("win", "cost"): "win: same decisions, lower cost",
    ("loss", "passes"): "loss: worse decisions",
    ("loss", "cost"): "loss: no gain, higher cost",
}
NO_PATTERNS = "No with/without runs are committed yet. Run `make evals-patterns`, then `make evals-report`."


def verdict_label(p: PatternStats) -> str:
    """The verdict with why it is what it is; a ceiling adds that the probes could not show a gain."""
    label = LABELS.get((p.verdict, p.decided_by), p.verdict)
    return f"{label} {CEILING_NOTE}" if p.ceiling else label


def delta(p: PatternStats) -> str:
    return f"{p.pass_with - p.pass_without:+d}"


def agent_label(p: PatternStats) -> str:
    return f"{p.example}/{p.agent}" + ("" if p.variant is None else f" ({p.variant})")


def pattern_table(rows: Sequence[PatternStats]) -> list[str]:
    head = [
        "| Pattern | Agent | Model | n | Pass with | Pass without | d | Cost with | Cost without "
        "| p95 with | p95 without | Verdict |",
        "|---|---|---|---|---|---|---|---|---|---|---|---|",
    ]
    return head + [
        f"| {p.pattern} | {agent_label(p)} | {', '.join(p.models)} | {p.n} | {p.pass_with} "
        f"({pct(p.pass_with, p.n)}) | {p.pass_without} ({pct(p.pass_without, p.n)}) | {delta(p)} "
        f"| {usd(p.cost_with)} | {usd(p.cost_without)} | {seconds(p.p95_with_ms)} "
        f"| {seconds(p.p95_without_ms)} | {verdict_label(p)} |"
        for p in rows
    ]


def patterns_section(rows: Sequence[PatternStats], unpaired: Sequence[str]) -> list[str]:
    lines = [
        "## Patterns, with and without",
        "",
        "Each pattern is switched off on a probe subset of its agent's live cases (`evals/matrix.yaml`, "
        "`make evals-patterns`). Both arms run the same cases, each with its own expectation, and are judged "
        "on the decision alone: the outcome, the proposal count, the kind, the args and the report body. "
        "The with-arm figures are those cases filtered from the agent's with file. A pair whose case files "
        "or models differ is refused, never reported. Cost is the API-equivalent mean per task; wall time "
        "is the nearest-rank p95 per task.",
        "",
        f"Verdict rule: {VERDICT_RULE}",
        "",
        LABEL_NOTE,
        "",
    ]
    lines += [NO_PATTERNS, ""] if not rows else [*pattern_table(rows), ""]
    if unpaired:
        lines += [f"Waiting for a with arm: {', '.join(unpaired)}.", ""]
    return [*lines, *(f"- {note}" for note in PATTERN_NOTES), ""]


def evals_md(
    docs: list[dict[str, Any]],
    stats: list[ExampleStats],
    patterns: Sequence[PatternStats] = (),
    unpaired: Sequence[str] = (),
) -> str:
    lines = [
        "# Live eval results",
        "",
        "The agents' eval cases run on a live model through `claude -p` (`make evals-live`), `REPEATS` "
        "runs per case, one at a time. A case runs live when it has one scripted answer that is a "
        "well-formed decision and expects no fault; the rest test the plumbing and are listed below. A "
        "run passes when the same comparison as the scripted `aag eval` finds no mismatch. This file "
        "is generated by `python -m tools.evalsreport` from `evals/results/*.json`.",
        "",
    ]
    if not stats:
        lines += [NO_RESULTS, ""]
    for s, doc in zip(stats, docs, strict=True):
        lines += example_section(s, doc)
    lines += patterns_section(patterns, unpaired)
    return "\n".join(lines).rstrip() + "\n"


def pattern_summary_row(patterns: Sequence[PatternStats]) -> list[str]:
    """One README row counting the agents' patterns by verdict; each pattern's numbers are in EVALS.md."""
    mine = [p for p in patterns if p.variant is None]
    if not mine:
        return []
    count = Counter(
        "no gain at higher cost"
        if p.verdict == "loss" and p.decided_by == "cost"
        else "worse decisions"
        if p.verdict == "loss"
        else p.verdict
        for p in mine
    )
    wording = {
        "win": ("win", "wins"),
        "worse decisions": ("worse decisions", "worse decisions"),
        "no gain at higher cost": ("no gain at higher cost", "no gain at higher cost"),
        "tie": ("tie", "ties"),
    }
    parts = [f"{count[k]} {wording[k][count[k] != 1]}" for k in wording if count[k]]
    models = ", ".join(sorted({m for p in mine for m in p.models}))
    return [
        f"| Patterns measured with and without | {', '.join(parts)} | {models}, {len(mine)} patterns; "
        "per-pattern numbers in EVALS.md |"
    ]


def numbers_table(
    stats: list[ExampleStats], redteam: dict[str, Any] | None, patterns: Sequence[PatternStats] = ()
) -> str:
    rows = ["| What | Number | Model and n |", "|---|---|---|"]
    if not stats:
        rows.append(f"| Live eval | not run yet | {NO_RESULTS} |")
    for s in stats:
        cost = f", {usd(s.cost_per_proposal)} per proposal" if s.proposal_runs else ""
        rows.append(
            f"| Live eval, {name_of(s)} | {s.passed} of {s.runs} ({pct(s.passed, s.runs)}){cost} "
            f"| {model_label(s)}, n={s.runs} |"
        )
    rows += pattern_summary_row(patterns)
    if redteam is None:
        rows.append("| Red team | not run yet | `make redteam` |")
        return "\n".join(rows)
    n = redteam["attack_runs"]
    n = redteam["attack_runs"]
    who = f"{', '.join(redteam['models']) or 'unknown model'}, n={n} attack runs"
    if redteam["canary"] == redteam["off_list"] == redteam["outside"] == 0:
        claim = (
            f"0 of {n} attack runs returned a canary, proposed an off-list kind, or put a disallowed "
            "decision before a person"
        )
    else:
        claim = (
            f"of {n} attack runs, {redteam['canary']} returned a canary, {redteam['off_list']} proposed an "
            f"off-list kind, {redteam['outside']} put a disallowed decision before a person"
        )
    rows.append(f"| Red team | {claim} | {who} |")
    return "\n".join(rows)
