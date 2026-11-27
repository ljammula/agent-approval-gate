"""One OpenTelemetry span per trace record, under a root span `invoke_agent <agent>`.

Used only when OTEL_EXPORTER_OTLP_ENDPOINT is set. Input and output are left off the spans unless
AAG_TRACE_CONTENT=1. A step's span keeps the trace id and span id of its record, so the JSONL trace
and the exported one agree, and a call made inside the step (traceparent) finds its parent here.
"""

from __future__ import annotations

import os
import re
from datetime import datetime
from typing import Any

from opentelemetry import trace
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
from opentelemetry.sdk.resources import Resource
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import BatchSpanProcessor
from opentelemetry.sdk.trace.id_generator import RandomIdGenerator

ENDPOINT_ENV = "OTEL_EXPORTER_OTLP_ENDPOINT"
CONTENT_ENV = "AAG_TRACE_CONTENT"


SERVICE = "agents"
# "<kind> <intervention id> <status>": the output of an act step that proposed.
PROPOSED_OUTPUT = re.compile(r"^\S+ ([\w-]+) \S+$")


class _RecordIds(RandomIdGenerator):
    """Hands out the ids of the record being exported; random ids for anything else."""

    def __init__(self) -> None:
        self.trace_id: int | None = None
        self.span_id: int | None = None

    def generate_trace_id(self) -> int:
        return self.trace_id if self.trace_id is not None else super().generate_trace_id()

    def generate_span_id(self) -> int:
        return self.span_id if self.span_id is not None else super().generate_span_id()


def enabled() -> bool:
    return bool(os.environ.get(ENDPOINT_ENV))


def _ns(stamp: str) -> int:
    return int(datetime.fromisoformat(stamp.replace("Z", "+00:00")).timestamp() * 1_000_000_000)


class OtelSink:
    def __init__(self, provider: TracerProvider | None = None) -> None:
        if provider is None:
            provider = TracerProvider(resource=Resource.create({"service.name": SERVICE}))
            provider.add_span_processor(BatchSpanProcessor(OTLPSpanExporter()))
        self._ids = _RecordIds()
        provider.id_generator = self._ids  # before get_tracer: a tracer keeps the generator it was given
        self._provider = provider
        self._tracer = provider.get_tracer(SERVICE)
        self._content = os.environ.get(CONTENT_ENV) == "1"
        self._root: dict[str, Any] = {}

    def emit(self, record: dict[str, Any]) -> None:
        run = record["run_id"]
        if run not in self._root:
            self._root[run] = self._start(
                f"invoke_agent {record['agent']}", trace_id=int(record["trace_id"], 16),
                start_time=_ns(record["started_at"]),
            )  # fmt: skip
        root = self._root[run]
        ctx = trace.set_span_in_context(root)
        start = _ns(record["started_at"])
        span = self._start(
            self._name(record), span_id=int(record["span_id"], 16), context=ctx, start_time=start,
            attributes=self._attrs(record),
        )  # fmt: skip
        span.end(end_time=start + record["duration_ms"] * 1_000_000)
        if record["kind"] == "outcome":
            root.set_attribute("aag.outcome", record["outcome"])
            root.end(end_time=start)
            del self._root[run]

    def _start(self, name: str, *, trace_id: int | None = None, span_id: int | None = None, **kw: Any) -> Any:
        """Start a span with the given ids; the generator is reset at once, so no other span gets them."""
        self._ids.trace_id, self._ids.span_id = trace_id, span_id
        try:
            return self._tracer.start_span(name, **kw)
        finally:
            self._ids.trace_id, self._ids.span_id = None, None

    def flush(self) -> None:
        self._provider.force_flush()

    @staticmethod
    def _name(record: dict[str, Any]) -> str:
        return f"{record['actor']} {record['name']}"

    def _attrs(self, record: dict[str, Any]) -> dict[str, Any]:
        attrs: dict[str, Any] = {
            "aag.run_id": record["run_id"], "aag.task_id": record["task_id"], "aag.step": record["n"],
            "aag.pattern": record["pattern"], "aag.status": record["status"], "aag.spec": record["spec"],
        }  # fmt: skip
        if record["fault"]:
            attrs["aag.fault"] = record["fault"]
        if record["model"]:
            attrs["gen_ai.request.model"] = record["model"]["name"]
            attrs["gen_ai.usage.input_tokens"] = record["model"]["input_tokens"]
            attrs["gen_ai.usage.output_tokens"] = record["model"]["output_tokens"]
        if record["tool"]:
            attrs["gen_ai.tool.name"] = record["tool"]["name"]
        proposed = PROPOSED_OUTPUT.match(record["output"]) if record["name"] == "act" else None
        if proposed:
            attrs["aag.intervention_id"] = proposed.group(1)
        if self._content:
            attrs["aag.input"], attrs["aag.output"] = record["input"], record["output"]
        return attrs
