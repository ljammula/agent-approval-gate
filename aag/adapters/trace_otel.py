"""One OpenTelemetry span per trace record, under a root span `invoke_agent <agent>`.

Used only when OTEL_EXPORTER_OTLP_ENDPOINT is set. Input and output are left off the spans unless
AAG_TRACE_CONTENT=1.
"""

from __future__ import annotations

import os
from datetime import datetime
from typing import Any

from opentelemetry import trace
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
from opentelemetry.sdk.resources import Resource
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import BatchSpanProcessor

ENDPOINT_ENV = "OTEL_EXPORTER_OTLP_ENDPOINT"
CONTENT_ENV = "AAG_TRACE_CONTENT"


def enabled() -> bool:
    return bool(os.environ.get(ENDPOINT_ENV))


def _ns(stamp: str) -> int:
    return int(datetime.fromisoformat(stamp.replace("Z", "+00:00")).timestamp() * 1_000_000_000)


class OtelSink:
    def __init__(self, provider: TracerProvider | None = None) -> None:
        if provider is None:
            provider = TracerProvider(resource=Resource.create({"service.name": "agents"}))
            provider.add_span_processor(BatchSpanProcessor(OTLPSpanExporter()))
        self._provider = provider
        self._tracer = provider.get_tracer("agents")
        self._content = os.environ.get(CONTENT_ENV) == "1"
        self._root: dict[str, Any] = {}

    def emit(self, record: dict[str, Any]) -> None:
        run = record["run_id"]
        if run not in self._root:
            root = self._tracer.start_span(
                f"invoke_agent {record['agent']}", start_time=_ns(record["started_at"])
            )
            self._root[run] = root
        root = self._root[run]
        ctx = trace.set_span_in_context(root)
        start = _ns(record["started_at"])
        span = self._tracer.start_span(
            self._name(record), context=ctx, start_time=start, attributes=self._attrs(record)
        )
        span.end(end_time=start + record["duration_ms"] * 1_000_000)
        if record["kind"] == "outcome":
            root.set_attribute("aag.outcome", record["outcome"])
            root.end(end_time=start)
            del self._root[run]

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
        if self._content:
            attrs["aag.input"], attrs["aag.output"] = record["input"], record["output"]
        return attrs
