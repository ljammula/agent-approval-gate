"""The gate port: how an agent claims work, proposes, reports and finishes."""

from __future__ import annotations

from typing import Any, Protocol

from aag.ports.types import Intervention, Report, Subject, Task


class GateDenied(Exception):
    """The gate answered and said no; the message is its reason. Never retried."""


class GateUnavailable(Exception):
    """The gate could not be reached, did not answer, or reported a failure of its own. Retried."""


class GatePort(Protocol):
    async def claim(self) -> Task | None: ...

    async def finish(self, task_id: str, outcome: str, note: str) -> None: ...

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
    ) -> Intervention: ...

    async def submit_report(self, *, task_id: str, title: str, body: str, evidence: list[str]) -> Report: ...
