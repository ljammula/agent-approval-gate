"""Parallel gather: the same result as the sequential one, the same fault, and the reads overlap."""

from __future__ import annotations

import asyncio
import time
from typing import Any

import pytest

from aag.adapters.clock import SystemClock
from aag.fakes.clock import FakeClock
from aag.fakes.gate import FakeGate
from aag.fakes.tools import FakeTools
from aag.fakes.trace import MemorySink
from aag.ports.clock import Clock
from aag.ports.model import Model
from aag.ports.tools import ToolError, ToolPort, ToolTimeout
from aag.ports.types import GatherStep, Spec, Subject, Task
from aag.runtime import spec as spec_mod
from aag.runtime import worker
from aag.runtime.faults import AgentFault
from aag.runtime.step import Ctx
from aag.runtime.trace import Tracer
from aag.tests.conftest import GADGET_SPEC


class NoModel:
    async def complete(self, request: Any) -> Any:
        raise AssertionError("gather does not call the model")


def task() -> Task:
    return Task(
        id="g1", kind="jam", subject=Subject(kind="gadget", id="g9"), claimed_at="2026-11-26T10:00:00.000Z"
    )


def make_ctx(spec: Spec, port: ToolPort, clock: Clock | None = None) -> tuple[Ctx, MemorySink]:
    sink, clock = MemorySink(), clock or FakeClock()
    model: Model = NoModel()
    deps = worker.Deps(FakeGate([]), port, model, clock, sink, "scripted", lambda n: bytes(range(1, n + 1)))
    tracer = Tracer(
        sink, clock, task_id="g1", agent=spec.name, spec=spec.ref, source="scripted",
        rand=lambda n: bytes(range(1, n + 1)),
    )  # fmt: skip
    return Ctx(deps, spec, task(), tracer), sink


def reads_spec(names: list[str], mode: str) -> Spec:
    base = spec_mod.load(GADGET_SPEC)
    steps = [GatherStep(tool=n, args={"gid": "task.subject.id"}, into=n, label=n) for n in names]
    return base.model_copy(update={"tools": names, "gather": steps, "expect": {}, "gather_mode": mode})


class SlowTools:
    """Every read sleeps, really; it records how many were in flight and in what sequence they began."""

    def __init__(self, delay_s: float) -> None:
        self.delay_s = delay_s
        self.in_flight = 0
        self.peak = 0
        self.events: list[tuple[str, str]] = []

    async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any:
        self.events.append(("start", name))
        self.in_flight += 1
        self.peak = max(self.peak, self.in_flight)
        try:
            await asyncio.sleep(self.delay_s)
        finally:
            self.in_flight -= 1
        self.events.append(("end", name))
        return {"read": name}


async def gather_with(names: list[str], mode: str, port: ToolPort) -> tuple[Any, MemorySink]:
    ctx, sink = make_ctx(reads_spec(names, mode), port)
    return await worker.gather(ctx), sink


async def test_parallel_result_equals_sequential() -> None:
    tools: dict[str, dict[str, Any]] = {
        "a": {"result": {"v": 1}},
        "b": {"fault": "error"},  # optional below: becomes the same "unavailable" text in both modes
        "c": {"result": "plain text"},
    }
    results = {}
    for mode in ("sequential", "parallel"):
        spec = reads_spec(["a", "b", "c"], mode)
        steps = [s.model_copy(update={"optional": s.into == "b"}) for s in spec.gather]
        ctx, sink = make_ctx(spec.model_copy(update={"gather": steps}), FakeTools(tools))
        results[mode] = (await worker.gather(ctx), sink)
    (seq, seq_sink), (par, par_sink) = results["sequential"], results["parallel"]
    assert (par.values, par.texts) == (seq.values, seq.texts)
    assert [r["name"] for r in seq_sink.records] == ["read a", "read b", "read c"]
    assert [r["name"] for r in par_sink.records] == [
        "fan out", "read a", "read b", "read c", "join",
    ]  # fmt: skip
    seq_reads = [(r["output"], r["fault"], r["note"]) for r in seq_sink.records]
    par_reads = [(r["output"], r["fault"], r["note"]) for r in par_sink.records[1:-1]]
    assert par_reads == seq_reads


async def test_first_mandatory_fault_in_spec_sequence_is_raised() -> None:
    class Racing:
        """b fails late with a timeout; c fails at once with an error. Spec sequence says b's is first."""

        def __init__(self) -> None:
            self.finished: list[str] = []

        async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any:
            if name == "b":
                await asyncio.sleep(0.02)
                self.finished.append(name)
                raise ToolTimeout(name)
            if name == "c":
                self.finished.append(name)
                raise ToolError("c failed")
            await asyncio.sleep(0.04)  # a is still running when both others have failed
            self.finished.append(name)
            return {"read": name}

    outcomes = {}
    for mode in ("sequential", "parallel"):
        port = Racing()
        ctx, sink = make_ctx(reads_spec(["a", "b", "c"], mode), port)
        with pytest.raises(AgentFault) as raised:
            await worker.gather(ctx)
        outcomes[mode] = (raised.value.code, [(r["name"], r["fault"]) for r in sink.records], port.finished)
        last_records = sink.records
    assert outcomes["parallel"][0] == outcomes["sequential"][0] == "tool_timeout"
    # c failed first in time, yet it is b's fault that is raised; and no sibling was cancelled
    assert outcomes["parallel"][2] == ["c", "b", "a"]
    assert outcomes["parallel"][1] == [
        ("fan out", None), ("read a", None), ("read b", "tool_timeout"), ("read c", "tool_error"),
        ("join", "tool_timeout"),
    ]  # fmt: skip
    join = next(r for r in last_records if r["name"] == "join")
    assert join["output"].startswith("read b failed") and "evidence" not in join["output"]


async def test_four_50ms_reads_finish_under_120ms() -> None:
    names = ["a", "b", "c", "d"]
    slow = SlowTools(0.05)
    await gather_with(names, "parallel", slow)
    assert slow.peak == 4
    assert [e[0] for e in slow.events[:4]] == ["start"] * 4  # all four began before any ended

    best = float("inf")
    for _ in range(5):
        begun = time.perf_counter()
        got, _ = await gather_with(names, "parallel", SlowTools(0.05))
        best = min(best, time.perf_counter() - begun)
    assert best < 0.120
    assert list(got.values) == names  # the spec's sequence, whatever finished first

    one_by_one = SlowTools(0.05)
    await gather_with(names, "sequential", one_by_one)
    assert one_by_one.peak == 1  # structural, so a loaded runner cannot make it flaky


async def test_a_read_record_carries_the_reads_own_duration() -> None:
    class Uneven:
        async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any:
            await asyncio.sleep({"a": 0.01, "b": 0.12}[name])
            return {"read": name}

    spec = reads_spec(["a", "b"], "parallel")
    ctx, sink = make_ctx(spec, Uneven(), SystemClock())
    await worker.gather(ctx)
    durations = {r["name"]: r["duration_ms"] for r in sink.records}
    assert durations["read a"] < 80 <= durations["read b"]  # not both measured when the join ran


class Hangs:
    """Every read starts and then waits, until the test cancels the run."""

    def __init__(self) -> None:
        self.started: list[str] = []

    async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any:
        self.started.append(name)
        await asyncio.sleep(60)


@pytest.mark.parametrize("mode", ["sequential", "parallel"])
async def test_a_cancelled_read_is_recorded_and_the_cancellation_propagates(mode: str) -> None:
    port = Hangs()
    ctx, sink = make_ctx(reads_spec(["a", "b", "c"], mode), port)
    task = asyncio.ensure_future(worker.gather(ctx))
    while len(port.started) < (3 if mode == "parallel" else 1):
        await asyncio.sleep(0.001)
    task.cancel()
    with pytest.raises(asyncio.CancelledError):
        await task
    reads = [r for r in sink.records if r["name"].startswith("read ")]
    assert [r["name"] for r in reads] == (
        ["read a", "read b", "read c"] if mode == "parallel" else ["read a"]
    )
    assert {(r["status"], r["fault"]) for r in reads} == {("fault", "cancelled")}


async def test_a_failed_mandatory_read_puts_its_fault_on_the_join_record() -> None:
    tools: dict[str, dict[str, Any]] = {"a": {"result": 1}, "b": {"fault": "timeout"}}
    ctx, sink = make_ctx(reads_spec(["a", "b"], "parallel"), FakeTools(tools))
    with pytest.raises(AgentFault):
        await worker.gather(ctx)
    join = sink.records[-1]
    assert (join["name"], join["status"], join["fault"]) == ("join", "fault", "tool_timeout")
    assert "evidence" not in join["output"]
