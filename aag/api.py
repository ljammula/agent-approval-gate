"""Public Python entry points for running an approval-gated agent."""

from __future__ import annotations

from collections.abc import Callable
from pathlib import Path

from aag.adapters import claude_cli, codex_cli, openai_http
from aag.adapters.clock import SystemClock
from aag.adapters.scripted import ScriptedModel
from aag.ports.clock import Clock
from aag.ports.gate import GatePort
from aag.ports.model import Model
from aag.ports.tools import ToolPort
from aag.ports.trace import TraceSink
from aag.ports.types import Spec
from aag.runtime import spec as spec_mod
from aag.runtime import worker


class _NoopSink:
    def emit(self, record: dict[str, object]) -> None:
        del record


def load_spec(path: str | Path) -> Spec:
    return spec_mod.load(Path(path))


def _deps(
    *,
    gate: GatePort,
    tools: ToolPort,
    model: Model,
    sink: TraceSink | None,
    clock: Clock | None,
    source: str,
) -> worker.Deps:
    clock = SystemClock() if clock is None else clock
    sink = _NoopSink() if sink is None else sink
    return worker.Deps(gate, tools, model, clock, sink, source)


async def run_once(
    spec: Spec,
    *,
    gate: GatePort,
    tools: ToolPort,
    model: Model,
    sink: TraceSink | None = None,
    clock: Clock | None = None,
    source: str = "live",
) -> worker.RunResult | None:
    return await worker.run(
        _deps(gate=gate, tools=tools, model=model, sink=sink, clock=clock, source=source), spec
    )


async def poll(
    spec: Spec,
    *,
    gate: GatePort,
    tools: ToolPort,
    model: Model,
    sink: TraceSink | None = None,
    clock: Clock | None = None,
    source: str = "live",
    once: bool = False,
    stop: Callable[[], bool] = lambda: False,
) -> int:
    deps = _deps(gate=gate, tools=tools, model=model, sink=sink, clock=clock, source=source)
    return await worker.poll(deps, spec, once=once, stop=stop)


def model_from_setting(setting: str) -> tuple[Model, str]:
    """Build the model and trace source named by AAG_MODEL."""
    kind, _, rest = setting.partition(":")
    if kind == "scripted" and rest:
        return ScriptedModel.from_file(Path(rest)), "scripted"
    if kind == "claude-cli":
        model, tiers = claude_cli.parse_setting(rest)
        return claude_cli.ClaudeCli(model, tiers=tiers), "live"
    if kind == "codex-cli":
        return codex_cli.CodexCli(rest or codex_cli.DEFAULT_MODEL), "live"
    if kind == openai_http.KIND:
        return openai_http.OpenAiHttp(rest), "live"
    raise ValueError(
        f"AAG_MODEL {setting!r}: use scripted:<file>, claude-cli[:<model>], codex-cli[:<model>] "
        f"or {openai_http.KIND}:<model-id>"
    )
