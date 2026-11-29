"""Where a live result file came from: the hash of the case files, the commit and the CLI version.

The hash covers every case file of the agent, not only the cases a run selected, so the two files of
a with/without pair match whatever subset each ran, and differ when a case was edited between them.
"""

from __future__ import annotations

import hashlib
import subprocess
import uuid
from collections.abc import Callable
from datetime import UTC, datetime
from pathlib import Path

from aag.evals.live import Provenance

Output = Callable[[list[str]], str | None]


def cases_sha256(evals_dir: Path) -> str:
    """SHA-256 over each case file's name and bytes, by file name."""
    digest = hashlib.sha256()
    for path in sorted(evals_dir.glob("*.yaml")):
        digest.update(path.name.encode() + b"\0" + path.read_bytes() + b"\0")
    return digest.hexdigest()


def spec_sha256(agent_dir: Path) -> str:
    """SHA-256 over the agent's spec, prompts and playbooks: every file under the agent directory except
    its eval cases (those have cases_sha256), by relative path."""
    digest = hashlib.sha256()
    for path in sorted(p for p in agent_dir.rglob("*") if p.is_file() and "__pycache__" not in p.parts):
        rel = path.relative_to(agent_dir)
        if rel.parts[0] == "evals":
            continue
        digest.update(rel.as_posix().encode() + b"\0" + path.read_bytes() + b"\0")
    return digest.hexdigest()


def command_output(argv: list[str]) -> str | None:
    """The first line a command prints, or None when it is missing, fails or hangs."""
    try:
        done = subprocess.run(argv, capture_output=True, text=True, timeout=15, check=False)
    except (OSError, subprocess.SubprocessError):
        return None
    lines = done.stdout.strip().splitlines()
    return lines[0] if done.returncode == 0 and lines else None


def collect(agent_dir: Path, setting: str, output: Output = command_output) -> Provenance:
    """The provenance of a run that starts now. `setting` is the model setting: its CLI names the version."""
    cli = setting.split(":", 1)[0].removesuffix("-cli")
    return Provenance(
        run_id=uuid.uuid4().hex,
        started_at=datetime.now(UTC).isoformat(timespec="microseconds"),
        git_commit=output(["git", "rev-parse", "HEAD"]),
        cli_version=output([cli, "--version"]),
        cases_sha256=cases_sha256(agent_dir / "evals"),
        spec_sha256=spec_sha256(agent_dir),
    )
