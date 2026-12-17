"""The command line: `python -m aag work|eval|walk|spec-check|lessons|trace-summary`."""

from __future__ import annotations

import argparse
import asyncio
import importlib
import json
import logging
import os
import signal
import sys
from collections.abc import Callable, Sequence
from dataclasses import asdict
from datetime import UTC, datetime
from pathlib import Path
from types import ModuleType
from typing import Any

from aag import api, lessons, trace_summary, walk
from aag.adapters import recording, trace_jsonl
from aag.adapters.claude_cli import ClaudeCli
from aag.adapters.clock import SystemClock
from aag.adapters.mcp_http import McpClient, McpGate, McpTools
from aag.adapters.scripted import ScriptedModel
from aag.evals import case as cases
from aag.evals import live, provenance, runner
from aag.ports.model import Model
from aag.ports.trace import TraceSink
from aag.ports.types import Spec
from aag.runtime import patterns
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
    t = sub.add_parser("trace-summary", help="summarize saved trace.v1 runs")
    t.add_argument("paths", nargs="+", type=Path, metavar="PATH")
    t.add_argument("--json", action="store_true", dest="json_out", help="print a JSON array")
    e = sub.add_parser("eval", help="run an agent directory's eval cases with the scripted model")
    e.add_argument("agent_dir", type=Path, help="a directory with spec.yaml and evals/*.yaml")
    e.add_argument("--live", action="store_true", help="run the cases a model decides on a live CLI model")
    e.add_argument("--repeats", type=int, help="with --live, runs per case (default 5)")
    e.add_argument(
        "--json", type=Path, dest="json_out", help="write scripted results or live runs to this file"
    )
    e.add_argument("--case", help="run only this case")
    e.add_argument(
        "--cases", help="run only these cases, a comma-separated list; with --live each must run live"
    )
    e.add_argument(
        "--judge",
        choices=live.JUDGES,
        help="with --live, what a run passes on: strict, the scripted run's whole comparison (default), or "
        "decision, the outcome, proposal count, kind, args and report body",
    )
    e.add_argument(
        "--without", metavar="PATTERN", help="switch one pattern off, and run each case's `without` entry"
    )
    e.add_argument("--variant", help="name this run's setting in the result file (meta.variant)")
    k = sub.add_parser("walk", help="run a pattern's case without and with it, and print the trace")
    k.add_argument("--unit", required=True, type=Path, help="docs/learn/units/<id>.json")
    k.add_argument("--live", action="store_true", help="use the live CLI model AAG_MODEL names")
    k.add_argument("--json", action="store_true", dest="json_out", help="print trace.v1 JSONL")
    k.add_argument("--write", action="store_true", help="record the traces into the unit file")
    ln = sub.add_parser("lessons", help="turn rejected proposals into draft eval cases and playbook rules")
    ln.add_argument(
        "--ledger", required=True, type=Path, help="a saved GET /v1/interventions?status=rejected"
    )
    ln.add_argument("--agent-dir", required=True, type=Path, help="a directory with spec.yaml")
    ln.add_argument(
        "--out", required=True, type=Path, help="where the drafts go (never an evals/ or playbooks/)"
    )
    ln.add_argument("--force", action="store_true", help="replace the cases/ and files of a non-empty --out")
    c = sub.add_parser("spec-check", help="validate a spec and report problems")
    c.add_argument("spec", type=Path)
    return p


def main(argv: Sequence[str] | None = None) -> int:
    args = parser().parse_args(argv)
    try:
        if args.command == "trace-summary":
            return trace_summary_cmd(args)
        if args.command == "spec-check":
            return spec_check(args.spec)
        if args.command == "lessons":
            return lessons_cmd(args)
        if args.command == "walk":
            return asyncio.run(walk.run(args.unit, live=args.live, as_json=args.json_out, write=args.write))
        if args.command == "eval":
            return asyncio.run(eval_cmd(args))
        return asyncio.run(work(args))
    except (spec_mod.SpecError, cases.CaseError, ValueError, OSError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2


def trace_summary_cmd(args: argparse.Namespace) -> int:
    rows = [asdict(row) for row in trace_summary.summarize(args.paths)]
    if args.json_out:
        print(json.dumps(rows))
    else:
        for row in rows:
            fields = [f"{key}={value}" for key, value in row.items() if value is not None]
            if row["status"] is None:
                fields.append("no outcome")
            print(json.dumps(" ".join(fields))[1:-1])
    return 0


def spec_check(path: Path) -> int:
    result = spec_mod.diagnose(path)
    if isinstance(result, list):
        for error in result:
            print("error:", " ".join(str(error).splitlines()), file=sys.stderr)
        return 2
    print(f"ok: {result}")
    return 0


def lessons_cmd(args: argparse.Namespace) -> int:
    spec = spec_mod.load(args.agent_dir / "spec.yaml")
    for path in lessons.run(lessons.load_ledger(args.ledger), spec, args.out, args.agent_dir, args.force):
        print(path)
    return 0


def scripted_model(entries: list[Any]) -> Model:
    return ScriptedModel(entries)


def ablate(spec: Spec, loaded: list[cases.Case], pattern_id: str | None) -> tuple[Spec, list[cases.Case]]:
    """The spec and cases as they run with one pattern switched off; unchanged when none is named."""
    if pattern_id is None:
        return spec, loaded
    return patterns.without(spec, pattern_id), [c.ablated(pattern_id) for c in loaded]


async def eval_cmd(args: argparse.Namespace) -> int:
    if args.live:
        if args.repeats is None:
            args.repeats = 5
        if args.judge is None:
            args.judge = "strict"
        return await eval_live(args)
    if args.repeats is not None:
        raise ValueError("--repeats requires --live")
    if args.judge is not None:
        raise ValueError("--judge requires --live")
    return await eval_dir(args.agent_dir, args.without, requested_cases(args), args.json_out)


def validate_cases(loaded: list[cases.Case], names: list[str] | None) -> None:
    known = {c.name for c in loaded}
    for name in names or []:
        if name not in known:
            raise ValueError(f"unknown case {name}")


async def eval_dir(
    agent_dir: Path, without: str | None = None, names: list[str] | None = None, json_out: Path | None = None
) -> int:
    spec = spec_mod.load(agent_dir / "spec.yaml")
    loaded = cases.load_dir(agent_dir / "evals")
    validate_cases(loaded, names)
    if names:
        loaded = [c for c in loaded if c.name in names]
    spec, loaded = ablate(spec, loaded, without)
    summary = await runner.run(spec, loaded, scripted_model)
    print("\n".join(summary.lines))
    if json_out:
        results = []
        for verdict in summary.verdicts:
            result = {"name": verdict.name, "passed": verdict.passed}
            if not verdict.passed:
                result["failure"] = "\n".join(verdict.mismatches)
            results.append(result)
        write_json(json_out, {"agent": spec.name, "without": without, "cases": results})
    return 0 if summary.passed else 1


def write_json(path: Path, doc: object) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(doc, indent=2, sort_keys=True) + "\n")


def example_name(agent_dir: Path) -> str:
    """`examples/<example>/agents/<agent>` is the example <example>; any other layout, the agent."""
    parts = agent_dir.resolve().parts
    return parts[-3] if len(parts) >= 3 and parts[-2] == "agents" else parts[-1]


def print_run(run: live.LiveRun, judge: str = "strict") -> None:
    mark = "ok  " if run.passed_under(judge) else "FAIL"
    print(f"{mark} {run.case} #{run.repeat + 1} {run.outcome} {run.wall_ms} ms")


def requested_cases(args: argparse.Namespace) -> list[str] | None:
    """The case names `--case` and `--cases` ask for, or None for every case."""
    names = [n.strip() for n in (args.cases or "").split(",") if n.strip()]
    if args.case:
        names.append(args.case)
    return names or None


def select_live(spec: Spec, loaded: list[cases.Case], names: list[str] | None) -> live.Selection:
    """The cases to run live, chosen from the spec as it is with every pattern on. A case that is asked
    for by name and does not run live is an error: a quiet drop would make the arms of a pair differ."""
    validate_cases(loaded, names)
    selection = live.select(
        loaded, names, chained=spec.chain is not None, orchestrated=spec.orchestrate is not None
    )
    if names and (dropped := [f"{n}: {why}" for n, why in selection.skipped]):
        raise ValueError("case not run live: " + "; ".join(dropped))
    if not selection.live:
        reasons = "; ".join(f"{name}: {why}" for name, why in selection.skipped)
        raise ValueError(f"no case runs live, every case is not run live ({reasons})")
    return selection


async def eval_live(args: argparse.Namespace) -> int:
    """Run the cases a model decides on the CLI model AAG_MODEL names (default claude-cli).

    With `--without P` the cases are the ones the with-spec selects and each keeps its own `expect`;
    only the spec has the pattern off, so both arms of a pair run the same task against the same bar."""
    if args.repeats < 1:
        raise ValueError("--repeats must be at least 1")
    setting = os.environ.get("AAG_MODEL") or "claude-cli"
    model, probe = recording.live_model(setting)
    with_spec = spec_mod.load(args.agent_dir / "spec.yaml")
    loaded = cases.load_dir(args.agent_dir / "evals")
    selection = select_live(with_spec, loaded, requested_cases(args))
    spec = with_spec if args.without is None else patterns.without(with_spec, args.without)
    print(f"live: {', '.join(c.name for c in selection.live) or 'none'}")
    for name, why in selection.skipped:
        print(f"not run live: {name} ({why})")
    prov = provenance.collect(args.agent_dir, setting)
    runs = await live.run_live(
        spec, selection, model, probe, repeats=args.repeats, make_clock=SystemClock,
        on_run=lambda run: print_run(run, args.judge),
    )  # fmt: skip
    passed = sum(1 for r in runs if r.passed_under(args.judge))
    print(f"{passed} of {len(runs)} runs passed")
    if args.json_out:
        doc = live.document(
            date=datetime.now(UTC).date().isoformat(), example=example_name(args.agent_dir),
            agent=spec.name, setting=setting, repeats=args.repeats, selection=selection, runs=runs,
            without=args.without, spec=spec.ref, judge=args.judge, provenance=prov, variant=args.variant,
        )  # fmt: skip
        write_json(args.json_out, doc)
    return 0 if passed == len(runs) else 1


def load_otel_sink() -> ModuleType:
    """The OpenTelemetry sink module, imported only when asked for (the extra may be absent)."""
    return importlib.import_module("aag.adapters.trace_otel")


def choose_sink(args: argparse.Namespace, *, load_otel: Callable[[], ModuleType] = load_otel_sink) -> FanOut:
    sinks: list[TraceSink] = []
    if args.trace == "-":
        sinks.append(trace_jsonl.StdoutSink())
    if args.trace_dir:
        sinks.append(trace_jsonl.DirSink(args.trace_dir))
    if os.environ.get("OTEL_EXPORTER_OTLP_ENDPOINT"):
        try:
            trace_otel = load_otel()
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
    if isinstance(model, ClaudeCli) and (missing := model.unmapped(spec.tiers_used)):
        raise ValueError(f"AAG_MODEL's tier map lacks {missing}, which {spec.ref} uses")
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
