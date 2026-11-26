"""Run the widget reset agent with in-memory ports and no server or model key."""

from __future__ import annotations

import asyncio
from pathlib import Path
from typing import Any

from aag.adapters.scripted import ScriptedModel
from aag.api import load_spec, run_once
from aag.ports.gate import GatePort
from aag.ports.tools import ToolPort
from aag.ports.types import Intervention, Report, Subject, Task


class MemoryGate:
    def __init__(self) -> None:
        self.task: Task | None = Task(
            id="task-1",
            kind="stuck",
            subject=Subject(kind="widget", id="widget-1"),
            payload={"state": "on"},
            claimed_at="2026-11-26T10:00:00Z",
        )
        self.proposal: dict[str, Any] | None = None

    async def claim(self) -> Task | None:
        task, self.task = self.task, None
        return task

    async def finish(self, task_id: str, outcome: str, note: str) -> None:
        del task_id, outcome, note

    async def propose(
        self,
        *,
        kind: str,
        subject: Subject,
        reason: str,
        evidence: list[str],
        expect: dict[str, str],
        args: dict[str, Any],
        client_key: str,
    ) -> Intervention:
        self.proposal = {
            "kind": kind,
            "subject": subject.model_dump(),
            "reason": reason,
            "evidence": evidence,
            "expect": expect,
            "args": args,
            "client_key": client_key,
        }
        return Intervention(id="proposal-1", kind=kind, status="pending_approval")

    async def submit_report(self, *, task_id: str, title: str, body: str, evidence: list[str]) -> Report:
        del task_id, title, body, evidence
        return Report(id="report-1")


class MemoryTools:
    async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any:
        del timeout_s
        if name != "get_widget":
            raise ValueError(f"unexpected tool: {name}")
        return {"id": args["id"], "state": "on"}


async def main() -> int:
    agent_dir = Path(__file__).parent / "agents" / "widget_reset"
    spec = load_spec(agent_dir / "spec.yaml")
    model = ScriptedModel.from_file(agent_dir / "scripted" / "demo.yaml")
    memory_gate = MemoryGate()
    gate: GatePort = memory_gate
    tools: ToolPort = MemoryTools()
    result = await run_once(spec, gate=gate, tools=tools, model=model, source="scripted")
    outcome = result.outcome if result else "no task"
    print(f"Outcome: {outcome}")
    print(f"Proposal: {memory_gate.proposal}")
    proposal = memory_gate.proposal
    return (
        0
        if result is not None
        and result.outcome == "proposed"
        and proposal is not None
        and proposal["kind"] == "reset"
        else 1
    )


if __name__ == "__main__":
    raise SystemExit(asyncio.run(main()))
