"""The data the ports carry: what the gate hands out and what an agent spec holds."""

from __future__ import annotations

from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field, model_validator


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


class IntegerBounds(BaseModel):
    model_config = ConfigDict(extra="forbid")

    min: int
    max: int


class ClaimField(BaseModel):
    """One typed field of the extracted claim. There is no string type: a field that holds free text
    would let outside words cross to the step that decides."""

    model_config = ConfigDict(extra="forbid")

    enum: list[str] | None = None
    integer: IntegerBounds | None = None
    boolean: Literal[True] | None = None

    @model_validator(mode="after")
    def _exactly_one_type(self) -> ClaimField:
        given = [name for name in ("enum", "integer", "boolean") if getattr(self, name) is not None]
        if len(given) != 1:
            raise ValueError("a claim field has exactly one type: enum, integer or boolean")
        if self.enum is not None and not self.enum:
            raise ValueError("an enum field lists at least one value")
        if self.integer is not None and self.integer.min > self.integer.max:
            raise ValueError("an integer field's min is above its max")
        return self


class Chain(BaseModel):
    """The prompt chain: free text is read, a typed claim is extracted from it, code checks the claim
    against what was gathered, and only the claim and the check reach the decide prompt."""

    model_config = ConfigDict(extra="forbid")

    tool: str
    args: dict[str, Any] = Field(default_factory=dict)
    into: str
    label: str
    fields: dict[str, ClaimField] = Field(min_length=1)
    match: dict[str, str] = Field(default_factory=dict)  # claim field -> dotted path into the gathered values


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
    # Pattern switches (aag/runtime/patterns.py): all default off.
    gather_mode: Literal["sequential", "parallel"] = "sequential"
    memory: Literal["none", "ledger"] = "none"
    chain: Chain | None = None
    limits: Limits = Field(default_factory=Limits)
    # Filled by the loader from the playbook files; never written in the YAML.
    playbook_text: dict[str, str] = Field(default_factory=dict, exclude=True)

    @property
    def ref(self) -> str:
        return f"{self.name}@{self.version}"
