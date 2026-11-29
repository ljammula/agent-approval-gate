"""The pattern registry and `aag eval --without`."""

from __future__ import annotations

import pytest

from aag import cli
from aag.runtime import patterns
from aag.tests.conftest import ROOT, widget_spec

WIDGET = ROOT / "examples" / "minimal" / "agents" / "widget_reset"


def test_without_unknown_pattern_is_refused(capsys: pytest.CaptureFixture[str]) -> None:
    assert cli.main(["eval", str(WIDGET), "--without", "nonesuch"]) == 2
    err = capsys.readouterr().err
    assert "unknown pattern 'nonesuch'" in err
    assert all(pattern_id in err for pattern_id in patterns.PATTERNS)


def test_without_a_pattern_the_spec_leaves_off_is_refused(capsys: pytest.CaptureFixture[str]) -> None:
    assert cli.main(["eval", str(WIDGET), "--without", "memory"]) == 2
    assert "without: widget_reset@1 does not switch on 'memory'; nothing to ablate" in capsys.readouterr().err


def test_without_switches_the_patterns_field_to_its_off_value() -> None:
    on = widget_spec().model_copy(update={"gather_mode": "parallel", "memory": "ledger"})
    off = patterns.without(on, "memory")
    assert (off.memory, off.gather_mode) == ("none", "parallel")
    assert patterns.enabled(on, "memory") and not patterns.enabled(off, "memory")


def test_a_case_naming_an_unknown_pattern_in_without_does_not_load(tmp_path: pytest.TempPathFactory) -> None:
    from aag.evals import case as case_mod

    path = tmp_path / "c.yaml"  # type: ignore[operator]
    path.write_text(
        "name: c\ntask: {kind: k, subject: {kind: s, id: i}}\nexpect: {outcome: waited}\n"
        "without: {nonesuch: {expect: {outcome: waited}}}\n"
    )
    with pytest.raises(case_mod.CaseError, match="unknown patterns"):
        case_mod.load(path)
