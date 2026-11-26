from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
from typing import Any

from agents.adapters.scripted import ScriptedModel
from agents.fakes.clock import FakeClock
from agents.fakes.gate import FakeGate
from agents.fakes.tools import FakeTools
from agents.fakes.trace import MemorySink
from agents.ports.types import Spec, Subject, Task
from agents.runtime import spec as spec_mod
from agents.runtime import worker

ROOT = Path(__file__).resolve().parents[2]
WIDGET_SPEC = ROOT / "cmd" / "aag-dev" / "agent" / "spec.yaml"
GADGET_SPEC = Path(__file__).parent / "fixtures" / "gadget" / "spec.yaml"

PROPOSE = {"action": "propose", "kind": "reset", "reason": "widget is stuck on", "evidence": ["state on"]}
WIDGET_TOOLS = {"get_widget": {"result": {"id": "w1", "state": "on"}}}


def widget_spec() -> Spec:
    return spec_mod.load(WIDGET_SPEC)


def widget_task(task_id: str = "t1") -> Task:
    return Task(
        id=task_id, kind="stuck", subject=Subject(kind="widget", id="w1"), payload={"state": "on"},
        claimed_at="2026-11-26T10:00:00.000Z",
    )  # fmt: skip


@dataclass
class Run:
    result: worker.RunResult | None
    gate: FakeGate
    sink: MemorySink
    clock: FakeClock
    tools: FakeTools
    model: ScriptedModel


async def run_with(
    spec: Spec,
    task: Task,
    answers: list[Any],
    tools: dict[str, dict[str, Any]],
    **gate_kwargs: Any,
) -> Run:
    gate, sink, clock, fake_tools, model = (
        FakeGate([task], **gate_kwargs),
        MemorySink(),
        FakeClock(),
        FakeTools(tools),
        ScriptedModel(answers),
    )
    deps = worker.Deps(gate, fake_tools, model, clock, sink, "scripted", lambda n: bytes(range(1, n + 1)))
    result = await worker.run(deps, spec)
    return Run(result, gate, sink, clock, fake_tools, model)


async def run_widget(answers: list[Any], tools: dict[str, dict[str, Any]] | None = None, **gate: Any) -> Run:
    return await run_with(
        widget_spec(), widget_task(), answers, WIDGET_TOOLS if tools is None else tools, **gate
    )
