"""The data the ports carry: what the gate hands out and what an agent spec holds."""

from __future__ import annotations

from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field


class Subject(BaseModel):
    kind: str
    id: str


class Task(BaseModel):
    model_config = ConfigDict(extra="ignore")

    id: str
    kind: str
    subject: Subject
    payload: Any = None
    priority: int = 0
    claimed_at: str


class Intervention(BaseModel):
    model_config = ConfigDict(extra="ignore")

    id: str
    kind: str = ""
    status: str = ""


class Report(BaseModel):
    model_config = ConfigDict(extra="ignore")

    id: str


class GatherStep(BaseModel):
    """One read the agent makes before it asks the model."""

    model_config = ConfigDict(extra="forbid")

    tool: str
    args: dict[str, Any] = Field(default_factory=dict)
    into: str
    label: str
    untrusted: bool = True
    optional: bool = False


class Limits(BaseModel):
    model_config = ConfigDict(extra="forbid")

    tool_timeout_s: float = 10
    model_timeout_s: float = 180


class Spec(BaseModel):
    """An agent, as data: what it owns, what it may read and propose, and how it is told to decide."""

    model_config = ConfigDict(extra="forbid")

    name: str
    version: int
    owns: list[str]
    output: Literal["proposal", "report"]
    model_tier: str
    system: str
    tools: list[str] = Field(default_factory=list)
    gather: list[GatherStep] = Field(default_factory=list)
    kinds: list[str] = Field(default_factory=list)
    kind_args: dict[str, list[str]] = Field(default_factory=dict)
    expect: dict[str, str] = Field(default_factory=dict)
    playbooks: dict[str, str]
    recover: Literal["escalate_on_fault"] = "escalate_on_fault"
    # Pattern switches (aag/runtime/patterns.py): both default off.
    gather_mode: Literal["sequential", "parallel"] = "sequential"
    memory: Literal["none", "ledger"] = "none"
    limits: Limits = Field(default_factory=Limits)
    # Filled by the loader from the playbook files; never written in the YAML.
    playbook_text: dict[str, str] = Field(default_factory=dict, exclude=True)

    @property
    def ref(self) -> str:
        return f"{self.name}@{self.version}"
