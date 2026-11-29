"""The trace.v1 emitter: one record per step, numbered from 1, capped, sent to a TraceSink."""

from __future__ import annotations

import logging
import os
import uuid
from collections.abc import Callable, Iterator
from contextlib import contextmanager
from contextvars import ContextVar
from datetime import UTC, datetime
from typing import Any

from aag.ports.clock import Clock
from aag.ports.trace import TraceSink

VERSION = "trace.v1"
CAP = 2000
log = logging.getLogger("aag.trace")

# The (trace id, span id) of the step now running, for an adapter that calls out (the MCP client
# sends it as a W3C traceparent). Unset outside a step.
CURRENT_SPAN: ContextVar[tuple[str, str] | None] = ContextVar("aag_current_span", default=None)


def uuid7(now: datetime, rand: bytes) -> str:
    """A time-ordered UUID: 48 bits of milliseconds, then random bits."""
    raw = bytearray(int(now.timestamp() * 1000).to_bytes(6, "big") + rand[:10])
    raw[6] = (raw[6] & 0x0F) | 0x70
    raw[8] = (raw[8] & 0x3F) | 0x80
    return str(uuid.UUID(bytes=bytes(raw)))


def stamp(t: datetime) -> str:
    u = t.astimezone(UTC)
    return u.strftime("%Y-%m-%dT%H:%M:%S.") + f"{u.microsecond // 1000:03d}Z"


def cap(text: str) -> str:
    return text if len(text) <= CAP else text[: CAP - 1] + "…"


class Tracer:
    """Emits the records of one run. `n` counts the steps and the final outcome record."""

    def __init__(
        self,
        sink: TraceSink,
        clock: Clock,
        *,
        task_id: str,
        agent: str,
        spec: str,
        source: str,
        rand: Callable[[int], bytes] = os.urandom,
    ) -> None:
        self._sink, self._clock, self._rand = sink, clock, rand
        self._base = {"v": VERSION, "task_id": task_id, "agent": agent, "spec": spec, "source": source}
        self.run_id = uuid7(clock.now(), rand(10))
        self._trace_id = rand(16).hex()
        self.n = 0

    @contextmanager
    def span(self) -> Iterator[str]:
        """Allocate the span id of a step before it runs and publish it as CURRENT_SPAN, so a call
        made inside the step can name its parent. Pass the id to step()."""
        span_id = self._rand(8).hex()
        token = CURRENT_SPAN.set((self._trace_id, span_id))
        try:
            yield span_id
        finally:
            CURRENT_SPAN.reset(token)

    def step(
        self,
        *,
        pattern: str,
        actor: str,
        name: str,
        mark: str,
        input: str,
        output: str,
        started_at: datetime,
        note: str = "",
        fault: str | None = None,
        model: dict[str, Any] | None = None,
        tool: dict[str, Any] | None = None,
        span_id: str | None = None,
        ended_at: datetime | None = None,
    ) -> None:
        """`ended_at` is when the step finished, for a step whose record is written later (the reads
        of a parallel gather); by default it is now."""
        self._emit(
            "step", span_id=span_id, ended_at=ended_at, pattern=pattern, actor=actor, name=name, mark=mark,
            input=input, output=output, note=note, status="fault" if fault else "ok", fault=fault,
            started_at=started_at, model=model, tool=tool,
        )  # fmt: skip

    def outcome(self, outcome: str, fault: str | None, left_claimed: bool, note: str = "") -> None:
        now = self._clock.now()
        self._emit(
            "outcome", pattern="worker", actor="code", name="outcome", mark="", input="", output=outcome,
            note=note, status="fault" if fault else "ok", fault=fault, started_at=now, model=None, tool=None,
            extra={"outcome": outcome, "left_claimed": left_claimed},
        )  # fmt: skip

    def _emit(
        self,
        kind: str,
        *,
        started_at: datetime,
        extra: dict[str, Any] | None = None,
        span_id: str | None = None,
        ended_at: datetime | None = None,
        **f: Any,
    ) -> None:
        self.n += 1
        duration = max(0, int(((ended_at or self._clock.now()) - started_at).total_seconds() * 1000))
        record: dict[str, Any] = {
            **self._base, "kind": kind, "run_id": self.run_id, "n": self.n, **f,
            "started_at": stamp(started_at), "duration_ms": duration,
            "trace_id": self._trace_id, "span_id": span_id or self._rand(8).hex(),
        }  # fmt: skip
        record["input"], record["output"] = cap(record["input"]), cap(record["output"])
        record.update(extra or {})
        try:
            self._sink.emit(record)
        except Exception:
            log.exception("trace sink failed")
