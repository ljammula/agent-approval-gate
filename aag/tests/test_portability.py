"""The runtime runs a second domain with no code change, and aag/ stays free of example words."""

from __future__ import annotations

import subprocess
import sys
from typing import Any

from aag.ports.types import Subject, Task
from aag.runtime import spec as spec_mod
from aag.tests.conftest import GADGET_SPEC, ROOT, run_with


async def test_a_gadget_spec_runs_through_the_same_runtime() -> None:
    spec = spec_mod.load(GADGET_SPEC)
    task = Task(
        id="g1", kind="jam", subject=Subject(kind="gadget", id="g7"), claimed_at="2026-11-26T10:00:00.000Z"
    )
    tools: dict[str, dict[str, Any]] = {
        "read_gadget": {"result": {"stats": {"load": 91}}},
        "read_notes": {"result": "ok"},
    }
    answer = {"action": "propose", "kind": "restart", "reason": "load is 91", "evidence": ["load 91"]}
    run = await run_with(spec, task, [answer], tools)
    assert run.result is not None and run.result.outcome == "proposed"
    sent = run.gate.proposals[0]
    assert (sent["kind"], sent["expect"], sent["client_key"]) == ("restart", {"load": "91"}, "g1:restart")
    assert run.sink.records[0]["spec"] == "gadget_unjam@3" and run.sink.records[0]["agent"] == "gadget_unjam"


def test_core_words_script_covers_agents() -> None:
    done = subprocess.run(
        [str(ROOT / "scripts" / "check-core-words.sh"), "core", "aag"],
        cwd=ROOT,
        capture_output=True,
        text=True,
    )
    assert done.returncode == 0, done.stdout + done.stderr


def test_cli_imports_without_the_otel_extra() -> None:
    # mcp itself needs opentelemetry-api; the `otel` extra adds only the SDK and the OTLP exporter.
    blocked = ["opentelemetry.sdk", "opentelemetry.exporter"]
    code = "import sys\n" + "".join(f"sys.modules[{m!r}] = None\n" for m in blocked) + "import aag.cli\n"
    done = subprocess.run(
        [sys.executable, "-c", code],
        cwd=ROOT,
        capture_output=True,
        text=True,
    )
    assert done.returncode == 0, done.stdout + done.stderr
