"""Read traces back through the CLI."""

import json
from pathlib import Path

import pytest

from aag import cli
from aag.adapters.trace_jsonl import DirSink
from aag.fakes.clock import FakeClock
from aag.fakes.trace import MemorySink
from aag.ports.trace import TraceSink
from aag.runtime.trace import Tracer


def record_run(sink: TraceSink, clock: FakeClock) -> str:
    trace = Tracer(sink, clock, task_id="t", agent="a", spec="a@1", source="scripted")
    for given, received in [(7, 3), (5, 2)]:
        trace.step(
            pattern="p",
            actor="model",
            name="ask",
            mark="",
            input="",
            output="",
            started_at=clock.now(),
            model={"name": "m", "input_tokens": given, "output_tokens": received},
        )
    trace.step(
        pattern="p",
        actor="tool",
        name="read",
        mark="",
        input="",
        output="",
        started_at=clock.now(),
        tool={"name": "read"},
        fault="timeout",
    )
    trace.outcome("stopped", "timeout", False)
    return trace.run_id


def test_totals(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    run = record_run(DirSink(tmp_path), FakeClock())
    args = ["trace-summary", str(tmp_path / f"{run}.jsonl")]
    expected = dict(
        run_id=run,
        agent="a",
        task_id="t",
        source="scripted",
        steps=3,
        model_calls=2,
        input_tokens=12,
        output_tokens=5,
        tool_calls=1,
        faulted_steps=1,
        duration_ms=4,
        status="fault",
        fault="timeout",
    )
    assert cli.main(args) == 0
    assert capsys.readouterr().out == " ".join(f"{k}={v}" for k, v in expected.items()) + "\n"
    assert cli.main([*args, "--json"]) == 0
    assert json.loads(capsys.readouterr().out) == [expected]


@pytest.mark.parametrize("complete", [True, False])
def test_without_usage(tmp_path: Path, capsys: pytest.CaptureFixture[str], complete: bool) -> None:
    clock = FakeClock()
    trace = Tracer(DirSink(tmp_path), clock, task_id="line\nbreak", agent="a", spec="a@1", source="live")
    trace.step(pattern="p", actor="model", name="ask", mark="", input="", output="", started_at=clock.now())
    if complete:
        trace.outcome("finished", None, False)
    args = ["trace-summary", str(tmp_path / f"{trace.run_id}.jsonl")]
    assert cli.main(args) == 0
    (line,) = capsys.readouterr().out.splitlines()
    assert ("status=ok" if complete else "no outcome") in line
    assert cli.main([*args, "--json"]) == 0
    (row,) = json.loads(capsys.readouterr().out)
    assert row["model_calls"] == 0
    assert row["status"] == ("ok" if complete else None)
    assert row["fault"] is None


@pytest.mark.parametrize(
    ("bad", "reason"),
    [(b"{", "JSON"), (b"", "JSON"), (b"NaN", "JSON"), (b"\xff", "UTF-8"), (None, "model.input_tokens")],
)
def test_bad_line(tmp_path: Path, capsys: pytest.CaptureFixture[str], bad: bytes | None, reason: str) -> None:
    run = record_run(DirSink(tmp_path), FakeClock())
    path = tmp_path / f"{run}.jsonl"
    first = path.read_bytes().splitlines()[0]
    if bad is None:
        obj = json.loads(first)
        obj["model"]["input_tokens"] = -1
        bad = json.dumps(obj).encode()
    path.write_bytes(first + b"\n" + bad + b"\n")
    assert cli.main(["trace-summary", str(path)]) == 2
    result = capsys.readouterr()
    assert not result.out
    assert result.err.startswith(f"error: {path}:2: ")
    assert reason in result.err


def test_split_runs(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    clock = FakeClock()
    sink = MemorySink()
    first = record_run(sink, clock)
    second = record_run(sink, clock)
    a, b, c, end, other, *_ = sink.records
    other["started_at"] = b["started_at"]
    direct = tmp_path / "direct"
    direct.write_text(json.dumps(other) + "\n" + json.dumps(end) + "\n" + json.dumps(c))
    nested = tmp_path / "nested"
    nested.mkdir()
    (nested / "ignored.jsonl").write_text("invalid")
    (tmp_path / "ignored.txt").write_text("invalid")
    part = tmp_path / "part.jsonl"
    part.write_text(json.dumps(b) + "\n" + json.dumps(a))
    args = ["trace-summary", str(direct), str(tmp_path), str(part)]
    assert cli.main(args) == 0
    one, two = capsys.readouterr().out.splitlines()
    assert first in one and "input_tokens=12 output_tokens=5" in one and "status=fault" in one
    assert second in two and "no outcome" in two
    assert cli.main([*args, "--json"]) == 0
    row, other_row = json.loads(capsys.readouterr().out)
    assert (row["run_id"], row["steps"], row["input_tokens"], row["duration_ms"]) == (first, 3, 12, 4)
    assert other_row["run_id"] == second and other_row["status"] is None


@pytest.mark.parametrize("problem", ["missing", "empty", "invalid"])
def test_path_error(tmp_path: Path, capsys: pytest.CaptureFixture[str], problem: str) -> None:
    record_run(DirSink(tmp_path), FakeClock())
    path = tmp_path / problem
    if problem == "empty":
        path.mkdir()
    if problem == "invalid":
        path.write_text("bad")
    assert cli.main(["trace-summary", str(next(tmp_path.glob("*.jsonl"))), str(path)]) == 2
    result = capsys.readouterr()
    assert not result.out
    assert str(path) in result.err
    if problem == "empty":
        assert "*.jsonl" in result.err
    if problem == "invalid":
        assert f"{path}:1:" in result.err
