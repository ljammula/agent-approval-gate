"""The data the ports carry: what the gate hands out and what an agent spec holds."""

from __future__ import annotations

from typing import Annotated, Any, Literal

from pydantic import BaseModel, ConfigDict, Field, field_validator, model_validator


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
    absent: bool = False  # the claim may be null when the text does not state it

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


# The steps that call the model.
MODEL_STEPS = ("extract", "decide", "evaluate", "optimize", "investigate", "orchestrate")


class Reflect(BaseModel):
    """Reflection: a critic checks the draft against the facts; one revision, then a person."""

    model_config = ConfigDict(extra="forbid")

    max_revisions: Literal[1] = 1


class VoteWhen(BaseModel):
    """Vote only when the value at `path` in the gathered values is at least `at_least`."""

    model_config = ConfigDict(extra="forbid")

    path: str
    at_least: int


class Vote(BaseModel):
    """Voting: `n` decide calls at once; the decision stands only when `agree` of them are the same."""

    model_config = ConfigDict(extra="forbid")

    n: int = Field(ge=2, le=9)
    agree: int = Field(ge=1)
    when: VoteWhen | None = None  # None: every task votes

    @model_validator(mode="after")
    def _agree_fits(self) -> Vote:
        if self.agree > self.n or self.agree * 2 <= self.n:
            raise ValueError("agree must be more than half of n and at most n, or two groups could both win")
        return self


class Budget(BaseModel):
    """Resource awareness: token or time caps for the task, and a model tier per step."""

    model_config = ConfigDict(extra="forbid")

    task_tokens: int | None = Field(default=None, gt=0)
    task_seconds: Annotated[float, Field(strict=True, gt=0, allow_inf_nan=False)] | None = None
    tiers: dict[str, str] = Field(default_factory=dict)  # model step -> tier; `model_tier` is the default

    @field_validator("task_tokens", "task_seconds")
    @classmethod
    def _non_null_cap(cls, value: float | None) -> float:
        if value is None:
            raise ValueError("omit an unused cap instead of setting it to null")
        return value

    @model_validator(mode="after")
    def _validate_budget(self) -> Budget:
        if self.task_tokens is None and self.task_seconds is None:
            raise ValueError("set task_tokens or task_seconds")
        unknown = sorted(set(self.tiers) - set(MODEL_STEPS))
        if unknown:
            raise ValueError(f"tiers names steps that call no model: {unknown}; known: {list(MODEL_STEPS)}")
        return self


class Retrieve(BaseModel):
    """Retrieval: coded values from the gathered facts become a search query; the sections found are
    added to the prompt as untrusted text, and a kind in `cite` must name one of them as evidence."""

    model_config = ConfigDict(extra="forbid")

    tool: str
    terms: list[str] = Field(min_length=1, max_length=8)  # dotted paths into the gathered values
    k: int = Field(ge=1, le=3)
    into: str
    label: str
    cite: list[str] = Field(default_factory=list)  # kinds whose proposal must cite a retrieved section
    kinds: list[str] = Field(default_factory=list)  # task kinds that search; none listed: every task does


class InvestigateTool(BaseModel):
    """One read the investigate loop may name. Its arguments are fixed here, never chosen by the model:
    each is a path into the task (`task.<path>`) or into a gathered value (`<into>.<path>`)."""

    model_config = ConfigDict(extra="forbid")

    tool: str
    args: dict[str, str] = Field(default_factory=dict)
    into: str
    label: str


class Investigate(BaseModel):
    """The investigate loop: the model names which listed reads to make, round by round, within a cap."""

    model_config = ConfigDict(extra="forbid")

    kinds: list[str] = Field(min_length=1)  # the task kinds that investigate
    plan: Literal["validate_before_run", "none"] = "validate_before_run"
    max_steps: int = Field(ge=1, le=6)  # reads in all, over every round
    tools: list[InvestigateTool] = Field(min_length=1)


class FigureSlice(BaseModel):
    """One count table: the rows of a gathered list, counted by the coded fields in `by`."""

    model_config = ConfigDict(extra="forbid", populate_by_name=True)

    source: str = Field(alias="from")  # dotted path into the gathered values, to a list of records
    by: list[str] = Field(min_length=1, max_length=4)


class Figures(BaseModel):
    """Grounded figures: code counts the gathered records into tables with fact ids, and the model's
    prose may name a count only through a `{<slice>.F<n>}` placeholder that code fills."""

    model_config = ConfigDict(extra="forbid")

    slices: dict[str, FigureSlice] = Field(min_length=1, max_length=6)


class Orchestrate(BaseModel):
    """Orchestrator-workers: the model names which slices get a worker, code caps the fan-out."""

    model_config = ConfigDict(extra="forbid")

    max_workers: int = Field(ge=1, le=3)


class Limits(BaseModel):
    model_config = ConfigDict(extra="forbid")

    tool_timeout_s: float = Field(default=10, gt=0, allow_inf_nan=False)
    model_timeout_s: float = Field(default=180, gt=0, allow_inf_nan=False)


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
    retrieve: Retrieve | None = None
    reflect: Reflect | None = None
    vote: Vote | None = None
    budget: Budget | None = None
    investigate: Investigate | None = None
    figures: Figures | None = None
    orchestrate: Orchestrate | None = None
    limits: Limits = Field(default_factory=Limits)
    # Filled by the loader from the playbook files; never written in the YAML.
    playbook_text: dict[str, str] = Field(default_factory=dict, exclude=True)

    @property
    def tiers_used(self) -> set[str]:
        """Every tier a model step of this spec can ask for."""
        return {self.model_tier, *(self.budget.tiers.values() if self.budget else ())}

    @property
    def ref(self) -> str:
        return f"{self.name}@{self.version}"
