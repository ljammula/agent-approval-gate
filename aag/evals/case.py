"""Eval cases: one YAML file per case. A case is a task, canned tool results, scripted answers and
what the run must come to."""

from __future__ import annotations

from pathlib import Path
from typing import Any

import yaml
from pydantic import BaseModel, ConfigDict, Field, ValidationError

from aag.ports.types import Subject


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


class Expect(BaseModel):
    model_config = ConfigDict(extra="forbid")

    outcome: str
    fault: str | None = None
    note_contains: str | None = None
    proposals: int | None = None
    reports: int | None = None
    proposal: ProposalExpect | None = None
    steps: list[str] | None = None


class Case(BaseModel):
    model_config = ConfigDict(extra="forbid")

    name: str
    task: CaseTask
    tools: dict[str, dict[str, Any]] = Field(default_factory=dict)
    model: list[Any] = Field(default_factory=list)
    expect: Expect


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
