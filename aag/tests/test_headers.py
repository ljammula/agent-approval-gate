"""Behaviour 17: every pattern file opens with the teaching header, in sequence.

A pattern file is any `aag/**/*.py` whose module docstring starts with `Pattern:`; none is listed here.
"""

from __future__ import annotations

import ast
import json
import re
from pathlib import Path

import pytest

from aag.runtime.patterns import PATTERNS

PKG = Path(__file__).resolve().parents[1]
ROOT = PKG.parent
SECTIONS = ["Pattern:", "Problem:", "Flow:", "Switch:", "Scenario:", "Cost:", "Not for:", "Eval:", "Walk:"]


def docstring(path: Path) -> str:
    return ast.get_docstring(ast.parse(path.read_text())) or ""


def discover() -> list[str]:
    """Every file under aag/ whose header starts with `Pattern:`, relative to aag/."""
    found = [p for p in sorted(PKG.rglob("*.py")) if docstring(p).startswith("Pattern:")]
    return [p.relative_to(PKG).as_posix() for p in found]


PATTERN_FILES = discover()


def header(rel: str) -> tuple[str, ast.Module]:
    tree = ast.parse((PKG / rel).read_text())
    doc = ast.get_docstring(tree)
    assert doc, f"{rel} has no header docstring"
    return doc, tree


def test_the_pattern_files_are_found() -> None:
    assert {"runtime/tools.py", "runtime/gather.py", "runtime/memory.py", "evals/runner.py"} <= set(
        PATTERN_FILES
    )


def test_every_built_unit_with_code_under_aag_has_a_pattern_header() -> None:
    built = json.loads((ROOT / "docs" / "learn" / "paths.json").read_text())["built_phase"]
    problems = []
    for unit_file in sorted((ROOT / "docs" / "learn" / "units").glob("*.json")):
        unit = json.loads(unit_file.read_text())
        code = unit.get("code")
        if not code or not code["file"].startswith("aag/") or code["phase"] > built:
            continue
        if code["file"].removeprefix("aag/") not in PATTERN_FILES:
            problems.append(
                f"{code['file']}: unit {unit['id']} names it as code.file but it has no Pattern: header"
            )
    assert not problems, "\n".join(problems)


@pytest.mark.parametrize("rel", PATTERN_FILES)
def test_header_has_the_sections_in_sequence(rel: str) -> None:
    doc, _ = header(rel)
    positions = [doc.find("\n" + s) if i else doc.find(s) for i, s in enumerate(SECTIONS)]
    assert all(p >= 0 for p in positions), (
        f"{rel}: missing {[s for s, p in zip(SECTIONS, positions, strict=True) if p < 0]}"
    )
    assert positions == sorted(positions), f"{rel}: sections out of sequence"
    assert doc.startswith("Pattern:")
    assert "Sources:" in doc.split("Problem:")[0]


@pytest.mark.parametrize("rel", PATTERN_FILES)
def test_a_walk_line_that_names_a_pattern_names_one_in_the_registry(rel: str) -> None:
    doc, _ = header(rel)
    walk = doc.split("\nWalk:")[1].strip()
    named = re.match(r"make walk P=(\S+)$", walk)
    if named:
        assert named.group(1) in PATTERNS, (
            f"{rel}: Walk names {named.group(1)!r}, not one of {sorted(PATTERNS)}"
        )
    else:
        assert walk.startswith("make "), f"{rel}: Walk must name a make target, got {walk!r}"


@pytest.mark.parametrize("rel", PATTERN_FILES)
def test_run_calls_one_named_function_per_flow_step(rel: str) -> None:
    doc, tree = header(rel)
    flow = doc.split("Flow:")[1].split("Switch:")[0]
    steps = re.findall(r"^\s+(\d+)\.\s", flow, re.MULTILINE)
    assert [int(s) for s in steps] == list(range(1, len(steps) + 1)), (
        f"{rel}: flow steps are not numbered 1..n"
    )
    runs = [n for n in tree.body if isinstance(n, ast.AsyncFunctionDef | ast.FunctionDef) and n.name == "run"]
    assert len(runs) == 1, f"{rel}: want exactly one public run()"
    calls = [
        c.func.id if isinstance(c.func, ast.Name) else c.func.attr
        for c in ast.walk(runs[0])
        if isinstance(c, ast.Call) and isinstance(c.func, ast.Name | ast.Attribute)
    ]
    assert len(calls) == len(steps), f"{rel}: run() makes {len(calls)} calls for {len(steps)} flow steps"
