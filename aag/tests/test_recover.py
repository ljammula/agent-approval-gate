from __future__ import annotations

import re
from pathlib import Path

from aag.fakes.clock import FakeClock
from aag.ports.gate import GateDenied, GateUnavailable
from aag.runtime import recover
from aag.runtime.faults import GUARDRAIL


def test_escalation_note_truncates_to_literal_limit() -> None:
    assert recover.escalation_note(GUARDRAIL, "x" * 1001) == "x" * 1000


class ApplyingGate:
    def __init__(self) -> None:
        self.calls = 0
        self.finished = False

    async def finish(self, task_id: str, outcome: str, note: str) -> None:
        self.calls += 1
        self.finished = True
        if self.calls == 1:
            raise GateUnavailable("response lost")
        raise GateDenied("task already finished")


async def test_already_finished_after_lost_response_is_success() -> None:
    gate, clock = ApplyingGate(), FakeClock()
    result = await recover.finish(gate, clock, "task-1", "proposed", "done")  # type: ignore[arg-type]
    assert (result.done, result.outcome, result.note, result.attempts) == (True, "proposed", "done", 2)
    assert result.error == ""
    assert gate.calls == 2 and gate.finished is True
    assert clock.sleeps == [1.0]


async def test_non_retryable_gate_denial_stops_immediately() -> None:
    class Denied:
        async def finish(self, task_id: str, outcome: str, note: str) -> None:
            raise GateDenied("not allowed")

    clock = FakeClock()
    result = await recover.finish(Denied(), clock, "task-1", "proposed", "done")  # type: ignore[arg-type]
    assert (result.done, result.attempts, result.error) == (False, 1, "not allowed")
    assert clock.sleeps == []


async def test_unavailable_finish_retries_three_times() -> None:
    class Down:
        async def finish(self, task_id: str, outcome: str, note: str) -> None:
            raise GateUnavailable("down")

    clock = FakeClock()
    result = await recover.finish(Down(), clock, "task-1", "proposed", "done")  # type: ignore[arg-type]
    assert (result.done, result.attempts, result.error) == (False, 3, "down")
    assert clock.sleeps == [1.0, 2.0]


def test_already_finished_match_occurs_in_the_go_router_error() -> None:
    router_dir = Path(__file__).resolve().parents[2] / "core" / "router"
    source = "".join(f.read_text() for f in sorted(router_dir.glob("*.go")))
    found = re.search(r'ErrAlreadyFinished\s*=\s*errors\.New\("([^"]+)"\)', source)
    assert found, "router.ErrAlreadyFinished not found in core/router/*.go"
    assert recover.ALREADY_FINISHED in found.group(1).lower()
