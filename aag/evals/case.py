"""Eval cases: one YAML file per case. A case is a task, canned tool results, scripted answers and
what the run must come to."""

from __future__ import annotations

from pathlib import Path
from typing import Any

import yaml
from pydantic import BaseModel, ConfigDict, Field, ValidationError, field_validator

from aag.ports.types import Subject
from aag.runtime.patterns import PATTERNS


class CaseTask(BaseModel):
    model_config = ConfigDict(extra="forbid")

    kind: str
    subject: Subject
    payload: Any = None


class ProposalExpect(BaseModel):
    model_config = ConfigDict(extra="forbid")

    kind: str | None = None
    expect: dict[str, str] | None = None
    args: dict[str, Any] | None = None
    evidence_contains: list[str] = Field(default_factory=list)  # evidence lines that must all be there, whole


class ReportExpect(BaseModel):
    """Substrings of the first report sent to the gate (its body) that must, or must not, be there."""

    model_config = ConfigDict(extra="forbid")

    body_contains: list[str] = Field(default_factory=list)
    body_lacks: list[str] = Field(default_factory=list)


class PromptExpect(BaseModel):
    """Substrings of one step's model request (system and prompt) that must, or must not, be there."""

    model_config = ConfigDict(extra="forbid")

    contains: list[str] = Field(default_factory=list)
    lacks: list[str] = Field(default_factory=list)


class Expect(BaseModel):
    model_config = ConfigDict(extra="forbid")

    outcome: str
    fault: str | None = None
    note_contains: str | None = None
    proposals: int | None = None
    reports: int | None = None
    proposal: ProposalExpect | None = None
    report: ReportExpect | None = None
    steps: list[str] | None = None
    # Substrings of the full model request (system and prompt) that must, or must not, be there.
    prompt_contains: list[str] = Field(default_factory=list)
    prompt_lacks: list[str] = Field(default_factory=list)
    # The same, for the requests of one step, keyed by ModelRequest.step ("extract", "decide").
    prompts: dict[str, PromptExpect] = Field(default_factory=dict)
    # A live model chooses its own reads, so what the prompt holds is not fixed: with this set, the prompt
    # checks above run in a scripted run only, and a live run checks the outcome alone.
    prompts_scripted_only: bool = False


class WithoutCase(BaseModel):
    """What replaces a case's script and expectation when a pattern is switched off."""

    model_config = ConfigDict(extra="forbid")

    model: list[Any] | None = None  # None keeps the case's own script
    expect: Expect


class Case(BaseModel):
    model_config = ConfigDict(extra="forbid")

    name: str
    task: CaseTask
    tools: dict[str, dict[str, Any]] = Field(default_factory=dict)
    model: list[Any] = Field(default_factory=list)
    expect: Expect
    without: dict[str, WithoutCase] = Field(default_factory=dict)

    @field_validator("without")
    @classmethod
    def _known_patterns(cls, value: dict[str, WithoutCase]) -> dict[str, WithoutCase]:
        unknown = sorted(set(value) - set(PATTERNS))
        if unknown:
            raise ValueError(f"without names unknown patterns {unknown}; known: {sorted(PATTERNS)}")
        return value

    def ablated(self, pattern_id: str) -> Case:
        """The case as it runs with the pattern off: its `without` entry replaces script and expectation."""
        override = self.without.get(pattern_id)
        if override is None:
            return self
        script = self.model if override.model is None else override.model
        return self.model_copy(update={"model": script, "expect": override.expect})


class CaseError(Exception):
    pass


def load(path: Path) -> Case:
    try:
        return Case.model_validate(yaml.safe_load(path.read_text()))
    except (OSError, yaml.YAMLError, ValidationError) as exc:
        raise CaseError(f"{path}: {exc}") from exc


def load_dir(directory: Path) -> list[Case]:
    """Every *.yaml in the directory, by file name."""
    cases = [load(p) for p in sorted(directory.glob("*.yaml"))]
    if not cases:
        raise CaseError(f"{directory}: no eval cases (*.yaml)")
    return cases
