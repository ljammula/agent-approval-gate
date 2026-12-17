"""Filesystem errors reach the person as one `error:` line and exit 2, never a traceback."""

from __future__ import annotations

from pathlib import Path

import pytest

from aag import cli
from aag.runtime import spec as spec_mod
from aag.tests.conftest import GADGET_SPEC, WIDGET_SPEC
from aag.tests.test_lessons import GADGET_DIR, LEDGER
from aag.tests.test_spec import broken, multiple_group_errors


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


def test_spec_check_reports_only_schema_errors(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    path = broken(tmp_path, alpha=True, beta=True, tools=[], playbooks={})
    assert cli.main(["spec-check", str(path)]) == 2
    out, err = capsys.readouterr()
    assert out == ""
    assert err.splitlines() == [
        "error: alpha: Extra inputs are not permitted",
        "error: beta: Extra inputs are not permitted",
    ]


def test_spec_check_valid(capsys: pytest.CaptureFixture[str]) -> None:
    assert cli.main(["spec-check", str(WIDGET_SPEC)]) == 0
    assert capsys.readouterr() == ("ok: widget_reset@1\n", "")


@pytest.mark.parametrize("content", [None, "tools: [", "[]"], ids=["missing", "malformed", "non-mapping"])
def test_spec_check_file_error(
    tmp_path: Path, capsys: pytest.CaptureFixture[str], content: str | None
) -> None:
    path = tmp_path / "spec.yaml"
    if content is not None:
        path.write_text(content)
    assert cli.main(["spec-check", str(path)]) == 2
    out, err = capsys.readouterr()
    assert out == ""
    if content == "[]":
        assert err == "error: file: the spec must be a YAML mapping\n"
    else:
        assert_one_error_line(err, path)
        assert err.startswith("error: file: cannot read ")


def test_spec_check_gather_and_kind_args(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    path = broken(tmp_path, tools=[], kind_args={"delete": []})
    assert cli.main(["spec-check", str(path)]) == 2
    out, err = capsys.readouterr()
    assert out == ""
    assert err.splitlines() == [
        "error: gather[0].tool: 'get_widget' is not in tools",
        "error: kind_args: keys must be in kinds: ['delete']",
    ]


def test_spec_check_one_error_per_group(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    assert cli.main(["spec-check", str(multiple_group_errors(tmp_path))]) == 2
    out, err = capsys.readouterr()
    assert out == ""
    assert err.splitlines() == [
        "error: playbooks.stuck: an owned task kind needs a playbook",
        "error: tools[0]: 'propose' is a gate tool; the tool port reaches read tools only",
        "error: gather[0].tool: 'get_widget' is not in tools",
        "error: expect.state: 'nothing.state' does not start at a gathered name (['widget'])",
        "error: kind_args: keys must be in kinds: ['delete']",
        "error: kinds: a proposal spec needs at least one kind",
    ]
