"""Behaviour 17: the four pattern files open with the teaching header, in sequence."""

from __future__ import annotations

import ast
import re
from pathlib import Path

import pytest

PKG = Path(__file__).resolve().parents[1]
PATTERN_FILES = ["runtime/tools.py", "runtime/guardrails.py", "runtime/recover.py", "evals/runner.py"]
SECTIONS = ["Pattern:", "Problem:", "Flow:", "Switch:", "Scenario:", "Cost:", "Not for:", "Eval:", "Walk:"]


def header(rel: str) -> tuple[str, ast.Module]:
    tree = ast.parse((PKG / rel).read_text())
    doc = ast.get_docstring(tree)
    assert doc, f"{rel} has no header docstring"
    return doc, tree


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
