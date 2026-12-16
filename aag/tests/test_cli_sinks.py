"""The CLI's trace sinks: one failing sink never costs the others a record, and a missing
OpenTelemetry extra is named."""

from __future__ import annotations

import argparse
import logging
from collections.abc import Callable
from types import ModuleType
from typing import Any

import pytest

from aag import cli

OTEL_MESSAGE = "OpenTelemetry tracing requires pip install 'agent-approval-gate[otel]'"


class Boom:
    def emit(self, record: dict[str, Any]) -> None:
        raise RuntimeError("sink down")

    def flush(self) -> None:
        raise RuntimeError("sink down")


class Recorder:
    def __init__(self) -> None:
        self.records: list[dict[str, Any]] = []
        self.flushes = 0

    def emit(self, record: dict[str, Any]) -> None:
        self.records.append(record)

    def flush(self) -> None:
        self.flushes += 1


def test_a_failing_sink_does_not_stop_the_next_one(caplog: pytest.LogCaptureFixture) -> None:
    recorder = Recorder()
    fan = cli.FanOut([Boom(), recorder])
    with caplog.at_level(logging.ERROR, logger="aag.cli"):
        fan.emit({"n": 1})
        fan.emit({"n": 2})
    assert recorder.records == [{"n": 1}, {"n": 2}]
    assert caplog.messages == ["trace sink failed"] * 2


def test_a_failing_flush_does_not_stop_the_next_one(caplog: pytest.LogCaptureFixture) -> None:
    recorder = Recorder()
    with caplog.at_level(logging.ERROR, logger="aag.cli"):
        cli.FanOut([Boom(), recorder]).flush()
    assert recorder.flushes == 1
    assert caplog.messages == ["trace sink flush failed"]


def raising(exc: ModuleNotFoundError) -> Callable[[], ModuleType]:
    def load() -> ModuleType:
        raise exc

    return load


def otel_args() -> argparse.Namespace:
    return argparse.Namespace(trace=None, trace_dir=None)


def test_choose_sink_names_the_missing_otel_extra(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://localhost:4318")
    missing = ModuleNotFoundError("no sdk", name="opentelemetry.sdk")
    with pytest.raises(ValueError, match=OTEL_MESSAGE.replace("[", r"\[").replace("]", r"\]")) as info:
        cli.choose_sink(otel_args(), load_otel=raising(missing))
    assert str(info.value) == OTEL_MESSAGE
    assert info.value.__cause__ is missing


def test_choose_sink_does_not_hide_another_missing_module(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://localhost:4318")
    other = ModuleNotFoundError("no other", name="other")
    with pytest.raises(ModuleNotFoundError) as info:
        cli.choose_sink(otel_args(), load_otel=raising(other))
    assert info.value is other
