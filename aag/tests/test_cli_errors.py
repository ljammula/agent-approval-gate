"""Filesystem errors reach the person as one `error:` line and exit 2, never a traceback."""

from __future__ import annotations

from pathlib import Path

import pytest

from aag import cli
from aag.runtime import spec as spec_mod
from aag.tests.conftest import GADGET_SPEC
from aag.tests.test_lessons import GADGET_DIR, LEDGER


def assert_one_error_line(err: str, path: Path) -> None:
    lines = err.strip().splitlines()
    assert len(lines) == 1
    assert lines[0].startswith("error:")
    assert str(path) in lines[0]
    assert "Traceback" not in err


def test_lessons_out_is_a_file(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    out = tmp_path / "outfile"
    out.touch()
    args = ["lessons", "--ledger", str(LEDGER), "--agent-dir", str(GADGET_DIR), "--out", str(out)]
    assert cli.main(args) == 2
    assert_one_error_line(capsys.readouterr().err, out)


def test_work_trace_dir_is_a_file(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    script = tmp_path / "script.yaml"
    script.write_text("answers: []\n")
    trace = tmp_path / "tracefile"
    trace.touch()
    monkeypatch.setenv("AAG_TOKEN", "t")
    monkeypatch.setenv("AAG_MODEL", f"scripted:{script}")
    monkeypatch.delenv("OTEL_EXPORTER_OTLP_ENDPOINT", raising=False)
    assert cli.main(["work", "--spec", str(GADGET_SPEC), "--once", "--trace-dir", str(trace)]) == 2
    assert_one_error_line(capsys.readouterr().err, trace)


def test_work_without_a_token_is_refused(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.delenv("AAG_TOKEN", raising=False)
    assert cli.main(["work", "--spec", str(GADGET_SPEC), "--once"]) == 2
    assert capsys.readouterr().err == "error: AAG_TOKEN is required (the agent's bearer token)\n"


def test_work_with_a_tier_map_missing_a_tier_is_refused(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setenv("AAG_TOKEN", "t")
    monkeypatch.setenv("AAG_MODEL", "claude-cli:large=sonnet")
    ref = spec_mod.load(GADGET_SPEC).ref
    assert cli.main(["work", "--spec", str(GADGET_SPEC), "--once"]) == 2
    assert capsys.readouterr().err == f"error: AAG_MODEL's tier map lacks ['small'], which {ref} uses\n"
