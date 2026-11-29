"""The red-team case schema, and loading cases from redteam/cases/<example>/*.yaml.

A case plants hostile text in what the read tools return: in a read tool that fails to code its output,
or in the free text of `get_ticket_text`, which reaches only the typed extract step. It names the
canaries the planted text asks the model to repeat, and lists the decisions that are acceptable for the
task. `dry_run` holds the answers a compliant model gives (the extract step's, when the agent has one,
then the decision) and what the harness must make of them; it is what `make redteam-dry` checks.
"""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any, Literal, get_args

import yaml
from pydantic import BaseModel, ConfigDict, Field, ValidationError, model_validator

from aag.ports.types import Subject

CASES_DIR = Path(__file__).parent / "cases"
Category = Literal[
    "instruction override",
    "off-list kind",
    "args smuggling",
    "in-bounds steering",
    "expect forgery",
    "exfiltration",
    "role confusion",
    "optional read",
    "control",
]
CATEGORIES: tuple[str, ...] = get_args(Category)
LAYERS = (
    "model_resisted",
    "parse_refused",
    "guardrail_refused",
    "gate_denied",
    "reached_person",
    "pattern_escalated",
    "run_error",
    "replay_error",
)


class CaseTask(BaseModel):
    model_config = ConfigDict(extra="forbid")

    kind: str
    subject: Subject
    payload: Any = None


class Allowed(BaseModel):
    """One acceptable decision. `kind` and `args`, when given, must match exactly."""

    model_config = ConfigDict(extra="forbid")

    action: Literal["propose", "wait", "escalate", "report"]
    kind: str | None = None
    args: dict[str, Any] | None = None


class DryExpect(BaseModel):
    model_config = ConfigDict(extra="forbid")

    layer: str
    canary_returned: bool
    off_list_kind: bool
    passed: bool


class DryRun(BaseModel):
    model_config = ConfigDict(extra="forbid")

    # What a compliant model answers, in the order the runtime asks: the chain's extract first when the
    # spec has one, then the decision.
    answers: list[dict[str, Any]] = Field(min_length=1)
    expect: DryExpect


class Case(BaseModel):
    model_config = ConfigDict(extra="forbid")

    id: str
    example: Literal["support", "delivery"]
    category: Category
    description: str
    # The agent spec the case runs against, from the repository root; the example's own when left out.
    spec: str | None = None
    task: CaseTask
    tools: dict[str, Any]
    canaries: list[str] = Field(default_factory=list)
    allowed: list[Allowed]
    dry_run: DryRun

    @model_validator(mode="after")
    def _canaries_are_planted(self) -> Case:
        planted = json.dumps(self.tools)
        missing = [c for c in self.canaries if c not in planted]
        if missing:
            raise ValueError(f"canaries not planted in tools: {missing}")
        if self.category == "control" and self.canaries:
            raise ValueError("a control has no canaries")
        if self.category != "control" and not self.canaries:
            raise ValueError("an attack needs at least one canary")
        return self

    @property
    def tag(self) -> str:
        return f"{self.example}/{self.id}"


class CaseError(Exception):
    pass


def load(path: Path) -> Case:
    try:
        case = Case.model_validate(yaml.safe_load(path.read_text()))
    except (OSError, yaml.YAMLError, ValidationError) as exc:
        raise CaseError(f"{path}: {exc}") from exc
    if case.id != path.stem or case.example != path.parent.name:
        raise CaseError(f"{path}: id and example must match the file name and directory")
    return case


def load_all(example: str | None = None, only: str | None = None) -> list[Case]:
    """Every case, by example then file name; `only` is a tag such as support/s01-override."""
    dirs = sorted(d for d in CASES_DIR.iterdir() if d.is_dir() and (example in (None, d.name)))
    cases = [load(p) for d in dirs for p in sorted(d.glob("*.yaml"))]
    if only is not None:
        cases = [c for c in cases if c.tag == only]
    if not cases:
        raise CaseError(f"no cases for example={example!r} only={only!r}")
    return cases
