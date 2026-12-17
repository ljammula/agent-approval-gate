"""The pieces every step shares: what a step is handed (Deps, Ctx), what it fills in (StepOut), what
the gather steps collect (Gathered) and `traced`, which writes the step's trace.v1 record."""

from __future__ import annotations

import asyncio
import os
from collections.abc import Callable, Iterator
from contextlib import contextmanager
from dataclasses import dataclass, field
from datetime import datetime
from typing import Any

from aag.ports.clock import Clock
from aag.ports.gate import GatePort
from aag.ports.model import Model, ModelError, ModelRefused, ModelReply, ModelRequest
from aag.ports.tools import ToolPort
from aag.ports.trace import TraceSink
from aag.ports.types import Spec, Task
from aag.runtime.faults import (
    CANCELLED,
    INTERNAL,
    MODEL_ERROR,
    MODEL_REFUSED,
    AgentFault,
)
from aag.runtime.figures import Tables
from aag.runtime.trace import Tracer


@dataclass
class Deps:
    gate: GatePort
    tools: ToolPort
    model: Model
    clock: Clock
    sink: TraceSink
    source: str  # "scripted" or "live": recorded on every trace record
    rand: Callable[[int], bytes] = os.urandom


@dataclass
class Ctx:
    deps: Deps
    spec: Spec
    task: Task
    tracer: Tracer
    spent: int = 0  # tokens the model has reported for this task so far (see `ask`)
    steps: int = 0  # reads the investigate loop has made for this task so far
    started_at: datetime | None = None
    model_started: bool = False


@dataclass
class Gathered:
    values: dict[str, Any] = field(default_factory=dict)
    texts: list[tuple[str, str]] = field(default_factory=list)  # (label, text for the prompt)
    # What retrieval found, by the name evidence cites it under (`<into>:<id>`), with its text.
    retrieved: dict[str, str] = field(default_factory=dict)
    # Values whose plain form in `values` differs from what the prompt shows, by name: the critic is
    # shown these, so it sees every fact as decide saw it.
    shown: dict[str, Any] = field(default_factory=dict)
    # The count tables of a spec with `figures`, built by code once the reads are in.
    tables: Tables | None = None
    # The runtime's own note for each optional read that failed, such as `<tool> did not answer in 10 s`.
    # Code wrote them, so a reason may name a failed read; the read's `{unavailable: ...}` value in
    # `values` is not trusted by its shape, since a hostile read could return the same shape.
    fault_notes: list[str] = field(default_factory=list)


@dataclass
class StepOut:
    """What a step fills in while it runs; `traced` writes it into the record."""

    output: str = ""
    note: str = ""
    fault: str | None = None
    model: dict[str, Any] | None = None
    tool: dict[str, Any] | None = None


@contextmanager
def traced(ctx: Ctx, *, pattern: str, actor: str, name: str, mark: str, input: str) -> Iterator[StepOut]:
    """Emit one record for the block, including expected and unexpected faults."""
    out, started = StepOut(), ctx.deps.clock.now()

    with ctx.tracer.span() as span_id:

        def record() -> None:
            ctx.tracer.step(
                pattern=pattern, actor=actor, name=name, mark=mark, input=input, output=out.output,
                started_at=started, note=out.note, fault=out.fault, model=out.model, tool=out.tool,
                span_id=span_id,
            )  # fmt: skip

        try:
            yield out
        except AgentFault as fault:
            out.fault, out.note = fault.code, fault.note
            if not out.output:
                out.output = f"{fault.note} ({fault.detail})" if fault.detail else fault.note
            record()
            raise
        except Exception as exc:
            out.fault, out.note = INTERNAL, f"{type(exc).__name__}: {exc}"
            if not out.output:
                out.output = out.note
            record()
            raise
        except asyncio.CancelledError:
            out.fault, out.note = CANCELLED, "the step was cancelled"
            if not out.output:
                out.output = out.note
            record()
            raise
        record()


async def ask(ctx: Ctx, request: ModelRequest) -> ModelReply:
    """One model call with the spec's time limit. A refusal, an error or a timeout is a fault. The
    tokens the reply reports are added to `ctx.spent`, which is what the token cap reads."""
    limit = ctx.spec.limits.model_timeout_s
    try:
        reply = await asyncio.wait_for(ctx.deps.model.complete(request), limit + 5.0)
        ctx.spent += reply.input_tokens + reply.output_tokens
        return reply
    except TimeoutError as exc:
        raise AgentFault(MODEL_ERROR, f"the model did not answer in {limit:g} s") from exc
    except ModelRefused as exc:
        raise AgentFault(MODEL_REFUSED, "the model refused to answer", str(exc)) from exc
    except ModelError as exc:
        raise AgentFault(MODEL_ERROR, "the model call failed", str(exc)) from exc
