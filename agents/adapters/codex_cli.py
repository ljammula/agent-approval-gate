"""The model port over `codex exec` on the owner's own login. API-key variables are removed; the
model runs with no tools, rules or user config, in an empty directory. The subprocess is behind a
runner, so tests never start one.
"""

from __future__ import annotations

import asyncio
import json
import os
import subprocess
import tempfile
from collections.abc import Callable, Mapping
from dataclasses import dataclass
from typing import Any

from agents.ports.model import ModelError, ModelReply, ModelRequest

STRIPPED_ENV = ("OPENAI_API_KEY", "CODEX_API_KEY")
DEFAULT_MODEL = "gpt-6-luna"


@dataclass
class RunOutput:
    returncode: int
    stdout: str
    stderr: str


Runner = Callable[[list[str], str, dict[str, str], float], RunOutput]


def subprocess_runner(argv: list[str], stdin: str, env: dict[str, str], timeout_s: float) -> RunOutput:
    try:
        done = subprocess.run(
            argv, input=stdin, capture_output=True, text=True, env=env, timeout=timeout_s, check=False
        )
    except subprocess.TimeoutExpired as exc:
        raise ModelError(f"codex timed out after {timeout_s:g} s") from exc
    except OSError as exc:
        raise ModelError(f"codex could not start: {exc}") from exc
    return RunOutput(done.returncode, done.stdout, done.stderr)


class CodexCli:
    def __init__(
        self,
        model: str = DEFAULT_MODEL,
        *,
        binary: str = "codex",
        runner: Runner = subprocess_runner,
        environ: Mapping[str, str] | None = None,
    ) -> None:
        self.model, self.binary, self._runner = model, binary, runner
        self._environ = environ

    def argv(self, workdir: str) -> list[str]:
        return [
            self.binary, "exec", "-m", self.model, "-s", "read-only", "--skip-git-repo-check",
            "--ephemeral", "--ignore-user-config", "--ignore-rules", "--json", "-C", workdir, "-",
        ]  # fmt: skip

    async def complete(self, request: ModelRequest) -> ModelReply:
        stdin = request.system
        if request.schema is not None:
            stdin += "\n\nThe answer must match this JSON schema:\n" + json.dumps(request.schema)
        stdin += "\n\n" + request.prompt
        source = os.environ if self._environ is None else self._environ
        env = {key: value for key, value in source.items() if key not in STRIPPED_ENV}
        with tempfile.TemporaryDirectory() as workdir:
            result = await asyncio.to_thread(self._runner, self.argv(workdir), stdin, env, request.timeout_s)
        return self._reply(result)

    def _reply(self, result: RunOutput) -> ModelReply:
        if result.returncode != 0:
            detail = (result.stderr or result.stdout).strip()[:500]
            raise ModelError(f"codex exited {result.returncode}: {detail}")
        message: str | None = None
        usage: dict[str, Any] = {}
        for line in result.stdout.splitlines():
            event = _json_object(line)
            if event is None:
                continue
            event_type = event.get("type")
            if event_type in ("turn.failed", "error"):
                raise ModelError(f"codex reported an error: {_event_message(event)[:500]}")
            if event_type == "item.completed":
                item = event.get("item")
                if isinstance(item, dict) and item.get("type") == "agent_message":
                    raw_text = item.get("text")
                    message = raw_text if isinstance(raw_text, str) else str(raw_text or "")
            if event_type == "turn.completed":
                raw_usage = event.get("usage")
                usage = raw_usage if isinstance(raw_usage, dict) else {}
        if message is None:
            raise ModelError("codex returned no agent message")
        return ModelReply(
            text=message,
            model=f"codex-cli:{self.model}",
            input_tokens=int(usage.get("input_tokens") or 0),
            output_tokens=int(usage.get("output_tokens") or 0),
        )


def _json_object(line: str) -> dict[str, Any] | None:
    try:
        value: Any = json.loads(line)
    except json.JSONDecodeError:
        return None
    return value if isinstance(value, dict) else None


def _event_message(event: dict[str, Any]) -> str:
    error = event.get("error")
    if isinstance(error, dict) and error.get("message") is not None:
        return str(error["message"])  # turn.failed: {"error": {"message": ...}}
    message = event.get("message")
    if message is not None:
        return str(message)  # error: {"message": ...}
    return json.dumps(event)
