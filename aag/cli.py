"""The command line: `python -m aag work|eval|spec-check`."""

from __future__ import annotations

import argparse
import asyncio
import logging
import os
import signal
import sys
from collections.abc import Sequence
from pathlib import Path
from typing import Any

from aag import api
from aag.adapters import trace_jsonl
from aag.adapters.clock import SystemClock
from aag.adapters.mcp_http import McpClient, McpGate, McpTools
from aag.adapters.scripted import ScriptedModel
from aag.evals import case as cases
from aag.evals import runner
from aag.ports.model import Model
from aag.ports.trace import TraceSink
from aag.runtime import spec as spec_mod

DEFAULT_URL = "http://127.0.0.1:8090/mcp"
log = logging.getLogger("aag.cli")


class FanOut:
    """Sends each record to every sink."""

    def __init__(self, sinks: list[TraceSink]) -> None:
        self._sinks = sinks

    def emit(self, record: dict[str, Any]) -> None:
        for sink in self._sinks:
            try:
                sink.emit(record)
            except Exception:
                log.exception("trace sink failed")

    def flush(self) -> None:
        """Send what a sink still holds (the OpenTelemetry batch); the others write at once."""
        for sink in self._sinks:
            flush = getattr(sink, "flush", None)
            if flush is not None:
                try:
                    flush()
                except Exception:
                    log.exception("trace sink flush failed")


def parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(prog="aag")
    sub = p.add_subparsers(dest="command", required=True)
    w = sub.add_parser("work", help="claim tasks and work them")
    w.add_argument("--spec", required=True, type=Path, help="the agent spec YAML")
    w.add_argument("--once", action="store_true", help="try one claim and exit")
    w.add_argument("--trace", choices=["-"], help="write trace records to stdout (logs go to stderr)")
    w.add_argument("--trace-dir", type=Path, help="write <run_id>.jsonl files here")
    e = sub.add_parser("eval", help="run an agent directory's eval cases with the scripted model")
    e.add_argument("agent_dir", type=Path, help="a directory with spec.yaml and evals/*.yaml")
    c = sub.add_parser("spec-check", help="load a spec and report the first problem")
    c.add_argument("spec", type=Path)
    return p


def main(argv: Sequence[str] | None = None) -> int:
    args = parser().parse_args(argv)
    try:
        if args.command == "spec-check":
            return spec_check(args.spec)
        if args.command == "eval":
            return asyncio.run(eval_dir(args.agent_dir))
        return asyncio.run(work(args))
    except (spec_mod.SpecError, cases.CaseError, ValueError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2


def spec_check(path: Path) -> int:
    spec = spec_mod.load(path)
    print(f"ok: {spec.ref}")
    return 0


def scripted_model(entries: list[Any]) -> Model:
    return ScriptedModel(entries)


async def eval_dir(agent_dir: Path) -> int:
    spec = spec_mod.load(agent_dir / "spec.yaml")
    summary = await runner.run(spec, cases.load_dir(agent_dir / "evals"), scripted_model)
    print("\n".join(summary.lines))
    return 0 if summary.passed else 1


def choose_sink(args: argparse.Namespace) -> FanOut:
    sinks: list[TraceSink] = []
    if args.trace == "-":
        sinks.append(trace_jsonl.StdoutSink())
    if args.trace_dir:
        sinks.append(trace_jsonl.DirSink(args.trace_dir))
    if os.environ.get("OTEL_EXPORTER_OTLP_ENDPOINT"):
        try:
            from aag.adapters import trace_otel
        except ModuleNotFoundError as exc:
            if exc.name and exc.name.startswith("opentelemetry"):
                raise ValueError(
                    "OpenTelemetry tracing requires pip install 'agent-approval-gate[otel]'"
                ) from exc
            raise
        sinks.append(trace_otel.OtelSink())
    return FanOut(sinks)


async def work(args: argparse.Namespace) -> int:
    spec = spec_mod.load(args.spec)
    token = os.environ.get("AAG_TOKEN")
    if not token:
        raise ValueError("AAG_TOKEN is required (the agent's bearer token)")
    model, source = api.model_from_setting(os.environ.get("AAG_MODEL", ""))
    client = McpClient(os.environ.get("AAG_URL", DEFAULT_URL), token)
    gate, tools, sink = McpGate(client), McpTools(client), choose_sink(args)
    stopping = False

    def request_stop() -> None:
        nonlocal stopping
        stopping = True

    for sig in (signal.SIGINT, signal.SIGTERM):
        asyncio.get_running_loop().add_signal_handler(sig, request_stop)
    try:
        return await api.poll(
            spec,
            gate=gate,
            tools=tools,
            model=model,
            sink=sink,
            clock=SystemClock(),
            source=source,
            once=args.once,
            stop=lambda: stopping,
        )
    finally:
        sink.flush()
