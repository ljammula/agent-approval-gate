"""Pattern: memory management (the ledger as memory). Sources: Gulli, "Agentic Design Patterns"
(Memory Management); Anthropic, "Building effective agents" (the augmented LLM: memory).

Problem: an agent that proposes again on a subject it already proposed on has no way to know the
first proposal was rejected, so it asks a person for the same refusal twice.

Flow:

    1. read ledger  the gate's ledger is asked for the subject's earlier interventions
    2. include      the newest five are rendered as coded lines, marked untrusted, and added to the
                    prompt after the reads

Switch: `memory: ledger` in the agent spec; the default is `none`. Switching it on is what allows the
one extra read, `list_interventions`; it is not added to `tools`.

Scenario: a stuck widget that was already proposed on and rejected. With the ledger in the prompt the
playbook's rule (a rejected kind is not proposed again) can fire; without it the agent proposes the
same thing again.

Cost: more prompt text and one more read per task; a stale ledger can mislead, and a ledger that
cannot be read leaves the agent as it was.

Not for: tasks where past results do not matter; free text (reasons, notes) is never in the ledger
view, so one run's words cannot steer another.

Eval: aag/tests/test_memory.py::test_ledger_lines_reach_the_prompt_as_untrusted_text,
test_a_failed_ledger_read_does_not_stop_the_run, test_only_the_newest_five_are_rendered.

Walk: make walk P=memory
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any

from aag.runtime import tools
from aag.runtime.faults import AgentFault
from aag.runtime.step import Ctx, Gathered, traced

PATTERN = "memory"
TOOL = "list_interventions"
LABEL = "Earlier proposals on this subject"
SHOWN = 5  # the newest this many are put in the prompt
UNAVAILABLE = "history unavailable"
NONE_YET = "none"
UNAVAILABLE_NOTE = "the ledger could not be read; the run continues without it"


@dataclass(frozen=True)
class Ledger:
    """What the gate's ledger said about the subject; `entries` is None when it could not be read."""

    entries: list[dict[str, Any]] | None


async def run(ctx: Ctx, gathered: Gathered) -> None:
    ledger = await read_ledger(ctx)
    include(ctx, gathered, ledger)


async def read_ledger(ctx: Ctx) -> Ledger:
    """Step 1: the subject's earlier interventions. A failed read is a fault in the record only."""
    subject = ctx.task.subject
    args = {"subject_kind": subject.kind, "subject_id": subject.id}
    with traced(
        ctx, pattern=PATTERN, actor="tool", name="read ledger", mark="[1 read ledger]",
        input=f"{TOOL}({subject.kind} {subject.id})",
    ) as out:  # fmt: skip
        out.tool = {"name": TOOL}
        try:
            value = await tools.call_with_limit(ctx.deps.tools, ctx.spec, TOOL, args)
        except AgentFault as fault:
            out.fault, out.note, out.output = fault.code, UNAVAILABLE_NOTE, UNAVAILABLE
            return Ledger(None)
        entries = entries_of(value)
        if entries is None:
            out.fault, out.note, out.output = "tool_error", UNAVAILABLE_NOTE, UNAVAILABLE
            return Ledger(None)
        out.output = counted(len(entries))
    return Ledger(entries)


def counted(n: int) -> str:
    return f"{n} earlier intervention{'' if n == 1 else 's'}"


def entries_of(value: Any) -> list[dict[str, Any]] | None:
    """The interventions in the tool's answer, or None when it is not the shape the gate sends."""
    items = value.get("interventions") if isinstance(value, dict) else value
    if not isinstance(items, list) or not all(isinstance(item, dict) for item in items):
        return None
    return items


def include(ctx: Ctx, gathered: Gathered, ledger: Ledger) -> None:
    """Step 2: the history goes into the prompt as untrusted text. Nothing goes into the values."""
    with traced(
        ctx, pattern=PATTERN, actor="code", name="include", mark="[2 include]",
        input=UNAVAILABLE if ledger.entries is None else counted(len(ledger.entries)),
    ) as out:  # fmt: skip
        text = tools.wrap_untrusted(render(ledger))
        gathered.texts.append((LABEL, text))
        out.output = text


def render(ledger: Ledger) -> str:
    """One `<kind> <status> <when>` line per intervention, newest first, at most SHOWN."""
    if ledger.entries is None:
        return UNAVAILABLE
    newest = sorted(ledger.entries, key=lambda e: str(e.get("created_at") or ""), reverse=True)[:SHOWN]
    return "\n".join(line(entry) for entry in newest) or NONE_YET


def line(entry: dict[str, Any]) -> str:
    when = entry.get("decided_at") or entry.get("created_at") or ""
    return f"{entry.get('kind', '')} {entry.get('status', '')} {when}".rstrip()
