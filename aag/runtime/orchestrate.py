"""Pattern: orchestrator-workers. Sources: Anthropic, "Building effective agents" (orchestrator-workers);
Gulli, "Agentic Design Patterns" (Multi-Agent Collaboration).

Problem: a brief over a period has several different things to look at, and one prompt that holds every
table gets a thin answer, and nothing stops a model that writes a number from writing a wrong one.

Flow:

    1. slice     code counts the gathered records into fact tables, one per slice the spec names
    2. plan      the model names which slices get a worker: names only, from a schema enum
    3. assign    code refuses a plan of more than three workers, a repeat, an unknown name or an empty
                 plan, before any worker runs
    4. work      the workers run at once, each over its own slice, each answering at most three short
                 lines; a line that breaks the figures rule drops that worker's whole finding
    5. combine   the model writes at most five lines from the findings that survived
    6. ground    code checks the lines, fills the counts and builds the report; a bad line, or no
                 finding left, is an ungrounded task for a person

Switch: `orchestrate: {max_workers: 3}` in the agent spec, with `figures:` (the slices) and
`output: report`; the default is none, and then one decide call writes the whole report over all the
tables and the same figures rule still applies to it.

Scenario: a daily brief over the ledger and the outcomes. The model names the slices worth a look (what
was decided, whether goals were met, why they were missed); a worker reads each table and says what
stands out in words and placeholders; code writes every number. A worker that writes "three" instead of
a placeholder is dropped, and the report says "1 of 3 findings dropped".

Cost: a plan call, up to three worker calls and a combine call in place of one decide call, and a
combine that can leave out or blur what a worker found. The figures rule proves every number is a count
code made, not that the words are true.

Not for: work one model call does in a pass, a task whose pieces the spec already fixes (use
`gather_mode: parallel`), or one that proposes an action (a report agent proposes nothing).

Eval: aag/tests/test_orchestrate.py::test_plan_over_three_is_refused_before_any_worker,
test_peak_workers_in_flight_is_at_most_three, test_worker_digit_drops_the_finding,
test_combine_digit_escalates, test_full_window_escalates, test_every_digit_in_the_body_comes_from_a_fact;
aag/tests/test_figures.py::test_uncoded_group_value_is_bucketed.

Walk: make walk P=orchestrator_workers
"""

from __future__ import annotations

import asyncio
import json
import re
from dataclasses import dataclass
from typing import Any

from pydantic import BaseModel, ConfigDict, Field, ValidationError

from aag.ports.model import ModelReply, ModelRequest
from aag.ports.types import Orchestrate
from aag.runtime import budget, decision, figures, prompt
from aag.runtime.decision import Decision
from aag.runtime.faults import BAD_JSON, GUARDRAIL, INTERNAL, UNGROUNDED, AgentFault
from aag.runtime.step import Ctx, Gathered, ask, traced

PATTERN = "orchestrator_workers"
MAX_WORKERS = 3  # the most workers any spec may allow
MAX_FINDING_LINES = 3
MAX_SUMMARY_LINES = 5
MAX_LINE = 200
MAX_EVIDENCE = 10
MALFORMED = "malformed answer"
FIGURES_LABEL = "Fact tables"
DATE = re.compile(r"\d{4}-\d{2}-\d{2}")
EMPTY_BODY = "Nothing to report: the sources hold no records for this period."
NOT_PLANNED = "guardrail: the plan names no slice"
TOO_MANY = "guardrail: the plan names more workers than the spec allows"
REPEATED = "guardrail: the plan names a slice twice"
NOT_OFFERED = "guardrail: the plan names a slice that was not offered"

PLAN_INSTRUCTION = (
    "You are the orchestrator of a brief over a period. Reply with exactly one JSON object and nothing else: "
    '{"workers": [names]}, with names taken only from the slices listed below, each at most once; name '
    "the slices that deserve a closer look. Names only: never text or numbers."
)
WORKER_INSTRUCTION = (
    "You are a worker with one table of counts from a brief over a period. Reply with exactly one JSON "
    'object and nothing else: {"lines": [{"text": "..."}]} with at most three lines of at most 200 '
    "characters, saying what stands out in this table. " + figures.RULES
)
COMBINE_INSTRUCTION = (
    "You are writing the summary of a brief from the workers' findings. Reply with exactly one JSON "
    'object and nothing else: {"summary": ["..."]} with at most five lines of at most 200 characters; '
    "keep what matters and say nothing the findings and tables do not support. " + figures.RULES
)


class Line(BaseModel):
    model_config = ConfigDict(extra="forbid")

    text: str


class Finding(BaseModel):
    """What one worker answers: at most three lines."""

    model_config = ConfigDict(extra="forbid")

    lines: list[Line] = Field(min_length=1, max_length=MAX_FINDING_LINES)


class Summary(BaseModel):
    """What the combine step answers: at most five lines."""

    model_config = ConfigDict(extra="forbid")

    summary: list[str] = Field(min_length=1, max_length=MAX_SUMMARY_LINES)


@dataclass(frozen=True)
class Worked:
    """One worker's finding, and why it was dropped when it was ("" when it stands)."""

    slice: str
    lines: list[str]
    dropped: str = ""

    @property
    def status(self) -> str:
        return f"dropped ({self.dropped})" if self.dropped else "kept"


def applies(ctx: Ctx) -> bool:
    return ctx.spec.orchestrate is not None


async def run(ctx: Ctx, gathered: Gathered) -> Decision:
    tables = slice_tables(ctx, gathered)
    names = await write_plan(ctx, tables)
    workers = assign(ctx, tables, names)
    findings = await work(ctx, tables, workers)
    lines = await combine(ctx, tables, findings)
    return ground(ctx, tables, findings, lines)


def tables_of(gathered: Gathered) -> figures.Tables:
    if gathered.tables is None:
        raise AgentFault(INTERNAL, "internal error", "orchestration ran for a spec without `figures`")
    return gathered.tables


def slice_tables(ctx: Ctx, gathered: Gathered) -> figures.Tables:
    """Step 1: the fact tables, by code, for the slices the spec names. Nothing is asked of a model when
    there is nothing to count or the source was cut at its cap."""
    tables = tables_of(gathered)
    figs = ctx.spec.figures
    with traced(
        ctx, pattern=PATTERN, actor="code", name="slice", mark="[1 slice]",
        input=", ".join(figs.slices) if figs else "",
    ) as out:  # fmt: skip
        if tables.full:
            out.output = "a source was cut at its cap; no model call"
        elif tables.empty:
            out.output = "no records in the period; a code-only report, no model call"
        else:
            out.output = "; ".join(f"{t.name}: {len(t.facts)} fact(s)" for t in tables.tables)
    return tables


def spec_of(ctx: Ctx) -> Orchestrate:
    """The orchestrate block; a spec without one never gets here."""
    if ctx.spec.orchestrate is None:
        raise AgentFault(INTERNAL, "internal error", "orchestration ran for a spec without `orchestrate`")
    return ctx.spec.orchestrate


def idle(tables: figures.Tables) -> bool:
    """Nothing is asked of a model: the period is empty or a source was cut."""
    return tables.empty or tables.full


def brief_body(ctx: Ctx, tables: figures.Tables, only: list[str] | None = None) -> str:
    """The task, the playbook and the tables (all of them, or just those named). The raw reads never reach
    an orchestration prompt: only counts of coded values do."""
    return prompt.build(ctx.spec, ctx.task, [(FIGURES_LABEL, tables.render(only))])


async def write_plan(ctx: Ctx, tables: figures.Tables) -> list[str]:
    """Step 2: the model names slices. No model call when there is nothing to look at."""
    offered = [table.name for table in tables.offered]
    if idle(tables):
        with traced(
            ctx, pattern=PATTERN, actor="code", name="plan", mark="[2 plan]", input="nothing to plan"
        ) as out:  # fmt: skip
            out.output = json.dumps({"workers": []})
        return []
    request = ModelRequest(
        system=f"{ctx.spec.system.strip()}\n\n{PLAN_INSTRUCTION}",
        prompt=f"{brief_body(ctx, tables)}\n\nSlices you may name:\n" + "\n".join(f"- {n}" for n in offered),
        schema=plan_schema(offered), tier=budget.run(ctx, "orchestrate"), step="plan",
        timeout_s=ctx.spec.limits.model_timeout_s,
    )  # fmt: skip
    with traced(
        ctx, pattern=PATTERN, actor="model", name="plan", mark="[2 plan]", input=request.prompt
    ) as out:  # fmt: skip
        reply = await ask(ctx, request)
        out.model = model_fields(reply)
        names = parse_plan(reply.text)
        out.output = json.dumps({"workers": names})
    return names


def plan_schema(offered: list[str]) -> dict[str, Any]:
    """The plan's JSON Schema: a list of slice names. The count is code's to refuse, not the schema's."""
    return {
        "type": "object",
        "properties": {"workers": {"type": "array", "items": {"type": "string", "enum": offered}}},
        "required": ["workers"],
        "additionalProperties": False,
    }


def model_fields(reply: ModelReply) -> dict[str, Any]:
    return {"name": reply.model, "input_tokens": reply.input_tokens, "output_tokens": reply.output_tokens}


def load_json(text: str, what: str) -> Any:
    """The JSON in a reply (fenced or not), or bad_json; the notes never repeat the model's text."""
    body = text.strip()
    fenced = decision.FENCE.match(body)
    if fenced:
        body = fenced.group(1)
    try:
        return json.loads(body)
    except json.JSONDecodeError as exc:
        raise AgentFault(BAD_JSON, f"the {what} is not JSON: {exc.msg}") from exc


def parse_plan(text: str) -> list[str]:
    raw = load_json(text, "plan")
    names = raw.get("workers") if isinstance(raw, dict) and set(raw) == {"workers"} else None
    if not isinstance(names, list) or not all(isinstance(name, str) for name in names):
        raise AgentFault(BAD_JSON, "the plan is not an object with only a list `workers` of names")
    return [str(name) for name in names]


def assign(ctx: Ctx, tables: figures.Tables, names: list[str]) -> list[str]:
    """Step 3: the plan, checked before any worker runs. A plan that is too long, repeats a slice, names
    one that was not offered or names none is a guardrail fault; the notes never say which name."""
    cap = min(spec_of(ctx).max_workers, MAX_WORKERS)
    with traced(
        ctx, pattern=PATTERN, actor="code", name="assign", mark="[3 assign]", input=json.dumps(names)
    ) as out:  # fmt: skip
        if idle(tables):
            out.output = "no workers: nothing to look at"
            return []
        offered = {table.name for table in tables.offered}
        if len(names) > cap:
            raise AgentFault(GUARDRAIL, TOO_MANY)
        if len(set(names)) != len(names):
            raise AgentFault(GUARDRAIL, REPEATED)
        if any(name not in offered for name in names):
            raise AgentFault(GUARDRAIL, NOT_OFFERED)
        if not names:
            raise AgentFault(GUARDRAIL, NOT_PLANNED)
        out.output = f"{len(names)} worker(s) of at most {cap}"
    return names


def worker_request(ctx: Ctx, tables: figures.Tables, name: str, tier: str) -> ModelRequest:
    body = brief_body(ctx, tables, [name])
    return ModelRequest(
        system=f"{ctx.spec.system.strip()}\n\n{WORKER_INSTRUCTION}",
        prompt=f"{body}\n\nYour slice: {name}", schema=finding_schema(), tier=tier, step="worker",
        timeout_s=ctx.spec.limits.model_timeout_s,
    )  # fmt: skip


def finding_schema() -> dict[str, Any]:
    text = {"type": "string", "maxLength": MAX_LINE}
    line = {
        "type": "object",
        "properties": {"text": text},
        "required": ["text"],
        "additionalProperties": False,
    }
    return {
        "type": "object",
        "properties": {
            "lines": {"type": "array", "items": line, "minItems": 1, "maxItems": MAX_FINDING_LINES}
        },
        "required": ["lines"],
        "additionalProperties": False,
    }


async def fan_out(ctx: Ctx, requests: list[ModelRequest]) -> list[ModelReply]:
    """The workers' calls at once. When one faults the others are cancelled and the fault is raised."""
    calls = [asyncio.ensure_future(ask(ctx, request)) for request in requests]
    try:
        return list(await asyncio.gather(*calls))
    except BaseException:
        for call in calls:
            call.cancel()
        await asyncio.gather(*calls, return_exceptions=True)
        raise


async def work(ctx: Ctx, tables: figures.Tables, workers: list[str]) -> list[Worked]:
    """Step 4: one worker per assigned slice, all at once. Each answer is parsed (a malformed one is
    bad_json) and then checked line by line against the figures rule; one bad line drops the finding."""
    if not workers:
        with traced(
            ctx, pattern=PATTERN, actor="code", name="work", mark="[4 work]", input="no workers"
        ) as out:  # fmt: skip
            out.output = "[]"
        return []
    tier = budget.run(ctx, "orchestrate")
    requests = [worker_request(ctx, tables, name, tier) for name in workers]
    with traced(
        ctx, pattern=PATTERN, actor="model", name="work", mark="[4 work]", input=", ".join(workers)
    ) as out:  # fmt: skip
        replies = await fan_out(ctx, requests)
        budget.stop_if_spent(ctx, "the workers")
        out.model = {
            "name": replies[0].model,
            "input_tokens": sum(r.input_tokens for r in replies),
            "output_tokens": sum(r.output_tokens for r in replies),
        }
        found = [
            vet(tables, name, parse_finding(reply.text)) for name, reply in zip(workers, replies, strict=True)
        ]
        out.output = "; ".join(f"{w.slice}: {w.status}" for w in found)
    return found


def parse_finding(text: str) -> list[str] | None:
    """The worker's lines, or None when its answer is not a finding: that worker's finding is dropped,
    as it is for a line that breaks the rule, and the brief goes on."""
    try:
        return [line.text for line in Finding.model_validate(load_json(text, "finding")).lines]
    except (ValidationError, AgentFault):
        return None


def line_problem(tables: figures.Tables, line: str, only: frozenset[str] | None) -> str:
    """The rule a line breaks, or "". The length is checked here, where the schema's cap is only a hint."""
    if len(line) > MAX_LINE:
        return figures.TOO_LONG
    return figures.check(line, tables, only)


def vet(tables: figures.Tables, name: str, lines: list[str] | None) -> Worked:
    """The finding as it stands, or dropped for the first line that breaks the rule or for an answer that
    is not a finding. A worker may name facts of its own slice only."""
    if lines is None:
        return Worked(name, [], MALFORMED)
    own = frozenset({name})
    problem = next((p for line in lines if (p := line_problem(tables, line, own))), "")
    return Worked(name, [] if problem else lines, problem)


async def combine(ctx: Ctx, tables: figures.Tables, findings: list[Worked]) -> list[str]:
    """Step 5: the summary, from the findings that survived. No model call when none did."""
    kept = [f for f in findings if not f.dropped]
    if not kept:
        with traced(
            ctx, pattern=PATTERN, actor="code", name="combine", mark="[5 combine]", input="no findings"
        ) as out:  # fmt: skip
            out.output = "[]"
        return []
    said = "\n".join(f"- {f.slice}: {line}" for f in kept for line in f.lines)
    request = ModelRequest(
        system=f"{ctx.spec.system.strip()}\n\n{COMBINE_INSTRUCTION}",
        prompt=f"{brief_body(ctx, tables)}\n\nFindings:\n{said}", schema=summary_schema(),
        tier=budget.run(ctx, "orchestrate"), step="combine", timeout_s=ctx.spec.limits.model_timeout_s,
    )  # fmt: skip
    with traced(
        ctx, pattern=PATTERN, actor="model", name="combine", mark="[5 combine]", input=request.prompt
    ) as out:  # fmt: skip
        reply = await ask(ctx, request)
        out.model = model_fields(reply)
        lines = parse_summary(reply.text)
        out.output = json.dumps(lines)
    return lines


def summary_schema() -> dict[str, Any]:
    return {
        "type": "object",
        "properties": {
            "summary": {
                "type": "array", "minItems": 1, "maxItems": MAX_SUMMARY_LINES,
                "items": {"type": "string", "maxLength": MAX_LINE},
            }
        },
        "required": ["summary"],
        "additionalProperties": False,
    }  # fmt: skip


def parse_summary(text: str) -> list[str]:
    try:
        return Summary.model_validate(load_json(text, "summary")).summary
    except ValidationError as exc:
        raise AgentFault(BAD_JSON, "the summary does not match the schema") from exc


def ground(ctx: Ctx, tables: figures.Tables, findings: list[Worked], lines: list[str]) -> Decision:
    """Step 6: the report, by code. A full source is escalated with a fixed note and an empty period gets a
    code-only report. Otherwise no surviving finding, or a summary line that breaks the rule, is ungrounded;
    else the counts are filled in and code writes the title, the tables, the tally and the evidence."""
    with traced(
        ctx, pattern=PATTERN, actor="code", name="ground", mark="[6 ground]", input=json.dumps(lines)
    ) as out:  # fmt: skip
        result = grounded(ctx, tables, findings, lines)
        out.output = f"{result.action}: {result.title or result.note}"
        out.note = tally(findings) if findings else ""
    return result


def grounded(ctx: Ctx, tables: figures.Tables, findings: list[Worked], lines: list[str]) -> Decision:
    if stopped := figures.stop(tables):
        return stopped
    if tables.empty:
        return Decision(action="report", title=title_of(ctx), body=EMPTY_BODY, evidence=["no records"])
    if not any(not f.dropped for f in findings):
        raise AgentFault(UNGROUNDED, "ungrounded: no worker finding passed the figures check")
    problem = next((p for line in lines if (p := line_problem(tables, line, None))), "")
    if problem:
        raise AgentFault(UNGROUNDED, f"ungrounded: a summary line breaks the figures rule ({problem})")
    return Decision(
        action="report",
        title=title_of(ctx),
        body=body_of(tables, findings, lines),
        evidence=evidence_of(tables, lines),
    )


def title_of(ctx: Ctx) -> str:
    """The title: the period's date when the task's payload names one as a date, else a plain title."""
    payload = ctx.task.payload
    start = payload.get("period_start") if isinstance(payload, dict) else None
    found = DATE.match(start) if isinstance(start, str) else None
    return f"Daily brief {found[0]}" if found else "Daily brief"


def tally(findings: list[Worked]) -> str:
    dropped = sum(1 for f in findings if f.dropped)
    return f"{dropped} of {len(findings)} findings dropped"


def body_of(tables: figures.Tables, findings: list[Worked], lines: list[str]) -> str:
    summary = "\n".join(f"- {figures.fill(line, tables)}" for line in lines)
    workers = "\n".join(f"- {f.slice}: {f.status}" for f in findings)
    shown = figures.table_text(tables)
    return f"Summary\n{summary}\n\nFigures\n{shown}\n\nWorkers\n{tally(findings)}\n{workers}"


def evidence_of(tables: figures.Tables, lines: list[str]) -> list[str]:
    """The facts the summary names, as code counted them; each slice's size when it names none."""
    named = figures.cited(lines, tables)
    shown = [fact.line() for fact in named] or [f"{t.name}: {len(t.facts)} fact(s)" for t in tables.offered]
    return shown[:MAX_EVIDENCE]
