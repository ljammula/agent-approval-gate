"""A gate port that serves a list of tasks and records what the agent sent."""

from __future__ import annotations

from typing import Any

from aag.ports.gate import GateDenied, GateUnavailable
from aag.ports.types import Intervention, Report, Subject, Task


class FakeGate:
    def __init__(
        self,
        tasks: list[Task] | None = None,
        *,
        deny_propose: str | None = None,
        finish_failures: int = 0,
        claim_failures: int = 0,
        propose_failures: int = 0,
        report_failures: int = 0,
    ) -> None:
        self.tasks = list(tasks or [])
        self.deny_propose = deny_propose
        self.finish_failures = finish_failures
        self.claim_failures = claim_failures
        self.propose_failures = propose_failures
        self.report_failures = report_failures
        self.calls: list[str] = []
        self.proposals: list[dict[str, Any]] = []
        self.reports: list[dict[str, Any]] = []
        self.finishes: list[tuple[str, str, str]] = []
        self.finish_attempts = 0

    async def claim(self) -> Task | None:
        self.calls.append("claim")
        if self.claim_failures > 0:
            self.claim_failures -= 1
            raise GateUnavailable("the gate is down")
        return self.tasks.pop(0) if self.tasks else None

    async def finish(self, task_id: str, outcome: str, note: str) -> None:
        self.calls.append("finish")
        self.finish_attempts += 1
        if self.finish_failures > 0:
            self.finish_failures -= 1
            raise GateUnavailable("the gate is down")
        self.finishes.append((task_id, outcome, note))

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
        self.calls.append("propose")
        if self.deny_propose is not None:
            raise GateDenied(self.deny_propose)
        if self.propose_failures > 0:
            self.propose_failures -= 1
            raise GateUnavailable("the gate is down")
        self.proposals.append(
            {
                "kind": kind,
                "subject": subject,
                "reason": reason,
                "evidence": evidence,
                "expect": expect,
                "args": args,
                "client_key": client_key,
            }  # fmt: skip
        )
        return Intervention(id=f"iv-{len(self.proposals)}", kind=kind, status="pending_approval")

    async def submit_report(self, *, task_id: str, title: str, body: str, evidence: list[str]) -> Report:
        self.calls.append("submit_report")
        if self.report_failures > 0:
            self.report_failures -= 1
            raise GateUnavailable("the gate is down")
        self.reports.append({"task_id": task_id, "title": title, "body": body, "evidence": evidence})
        return Report(id=f"rep-{len(self.reports)}")
