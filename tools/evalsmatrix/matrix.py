"""The run matrix of `make evals-patterns`: which live runs there are, what they write, how many calls."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
from typing import Any

import yaml
from pydantic import BaseModel, ConfigDict, Field, model_validator

from aag.evals import case as case_mod
from aag.evals import live
from aag.ports.types import Spec
from aag.runtime import patterns
from aag.runtime import spec as spec_mod

ROOT = Path(__file__).resolve().parents[2]
MATRIX = ROOT / "evals" / "matrix.yaml"
RESULTS = ROOT / "evals" / "results"


class MatrixAgent(BaseModel):
    model_config = ConfigDict(extra="forbid")

    dir: str
    repeats: int | None = Field(default=None, ge=1)
    # An entry with its own `model` runs both its arms on that AAG_MODEL setting instead of the caller's, and
    # names its files with `variant`, so its result files sit beside the entry of the same agent without one.
    model: str | None = None
    variant: str | None = None
    without: dict[str, list[str]]

    @model_validator(mode="after")
    def _model_and_variant_go_together(self) -> MatrixAgent:
        if (self.model is None) != (self.variant is None):
            raise ValueError(f"{self.dir}: `model` and `variant` are set together, or neither")
        return self


class Matrix(BaseModel):
    model_config = ConfigDict(extra="forbid")

    repeats: int = Field(ge=1)
    agents: list[MatrixAgent]


@dataclass(frozen=True)
class Run:
    agent_dir: str
    example: str
    agent: str
    pattern: str | None  # None: the with arm
    cases: list[str] | None  # None: the agent's whole live selection
    repeats: int
    out: Path
    calls: int  # an upper bound on `claude -p` calls
    model: str | None = None  # the AAG_MODEL setting of this run; None: the caller's environment
    variant: str | None = None  # written to meta.variant and to the file name


def load(path: Path = MATRIX) -> Matrix:
    return Matrix.model_validate(yaml.safe_load(path.read_text()))


def calls_per_task(spec: Spec, kind: str) -> int:
    """An upper bound on the model calls of one task of `kind`: the decide call, and what the spec's
    patterns add. A vote counts on every task although it fires only near its threshold; a redraft is
    not counted."""
    calls = 1
    if spec.chain is not None:
        calls += 1
    if spec.vote is not None:
        calls += spec.vote.n - 1
    if spec.reflect is not None:
        calls += 1
    if spec.investigate is not None and kind in spec.investigate.kinds:
        calls += spec.investigate.max_steps + 1  # the last plan call returns no reads (investigate.py:64)
    if spec.orchestrate is not None:
        calls += 1 + spec.orchestrate.max_workers
    return calls


def out_path(date: str, example: str, agent: str, pattern: str | None, variant: str | None = None) -> Path:
    """`<date>-<example>-<agent>[-<variant>][-without-<pattern>].json`."""
    tag = "" if variant is None else f"-{variant}"
    suffix = "" if pattern is None else f"-without-{pattern}"
    return RESULTS / f"{date}-{example}-{agent}{tag}{suffix}.json"


def live_cases(agent_dir: Path, spec: Spec) -> dict[str, str]:
    """The cases that run live, by name, with each one's task kind."""
    selection = live.select(
        case_mod.load_dir(agent_dir / "evals"),
        chained=spec.chain is not None,
        orchestrated=spec.orchestrate is not None,
    )
    return {c.name: c.task.kind for c in selection.live}


def calls(spec: Spec, kinds: dict[str, str], names: list[str], repeats: int) -> int:
    return repeats * sum(calls_per_task(spec, kinds[n]) for n in names)


def check_agent(agent: MatrixAgent, root: Path) -> Spec:
    """The agent's spec, after checking every pattern and probe case the matrix names for it."""
    agent_dir = root / agent.dir
    spec = spec_mod.load(agent_dir / "spec.yaml")
    live_names = set(live_cases(agent_dir, spec))
    for pattern_id, names in agent.without.items():
        patterns.without(spec, pattern_id)  # unknown pattern, or one the spec never switches on
        not_live = sorted(set(names) - live_names)
        if not_live:
            raise ValueError(f"{agent.dir}: {pattern_id} names cases that do not run live: {not_live}")
    return spec


def plan(
    matrix: Matrix,
    date: str,
    *,
    repeats: int | None = None,
    only: set[str] | None = None,
    with_arm: bool = False,
    root: Path = ROOT,
) -> list[Run]:
    """Every run in order: per agent, the with arm, then one without arm per pattern. The with arm is always
    the agent's full live selection, so its file is never partial. `only` keeps the named patterns and their
    without arms alone; `with_arm` adds the full with arm of each agent they belong to. `repeats` overrides
    the matrix."""
    if repeats is not None and repeats < 1:
        raise ValueError("--repeats must be at least 1")
    known = {p for agent in matrix.agents for p in agent.without}
    if only and (unknown := sorted(only - known)):
        raise ValueError(
            f"no agent in the matrix defines {', '.join(unknown)}; known: {', '.join(sorted(known))}"
        )
    runs: list[Run] = []
    for agent in matrix.agents:
        chosen = {p: c for p, c in agent.without.items() if only is None or p in only}
        if not chosen:
            continue
        spec = check_agent(agent, root)
        agent_dir = root / agent.dir
        n = repeats or agent.repeats or matrix.repeats
        example, name = agent_dir.parts[-3], spec.name
        kinds = live_cases(agent_dir, spec)
        if only is None or with_arm:
            runs.append(
                Run(agent.dir, example, name, None, None, n,
                    out_path(date, example, name, None, agent.variant),
                    calls(spec, kinds, list(kinds), n), agent.model, agent.variant)
            )  # fmt: skip
        for pattern_id, names in chosen.items():
            ablated = patterns.without(spec, pattern_id)
            runs.append(
                Run(agent.dir, example, name, pattern_id, names, n,
                    out_path(date, example, name, pattern_id, agent.variant),
                    calls(ablated, kinds, names, n), agent.model, agent.variant)
            )  # fmt: skip
    return runs


def command(run: Run) -> list[str]:
    """The `aag eval` command line of one run; a run with its own model starts with `env AAG_MODEL=`."""
    argv = [] if run.model is None else ["env", f"AAG_MODEL={run.model}"]
    argv += ["uv", "run", "--locked", "python", "-m", "aag", "eval", run.agent_dir, "--live"]
    argv += ["--judge", "decision", "--repeats", str(run.repeats), "--json", str(run.out)]
    if run.cases is not None:
        argv += ["--cases", ",".join(run.cases)]
    if run.pattern is not None:
        argv += ["--without", run.pattern]
    if run.variant is not None:
        argv += ["--variant", run.variant]
    return argv


def describe(run: Run) -> str:
    arm = "with" if run.pattern is None else f"without {run.pattern}"
    cases = "all live cases" if run.cases is None else ", ".join(run.cases)
    model = "" if run.model is None else f" [{run.model}]"
    return f"{run.example}/{run.agent}{model} {arm}: {cases}; {run.repeats} repeats; up to {run.calls} calls"


def summary(runs: list[Run]) -> dict[str, Any]:
    return {"runs": len(runs), "calls": sum(r.calls for r in runs)}
