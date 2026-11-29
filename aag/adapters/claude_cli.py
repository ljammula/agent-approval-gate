"""The model port over `claude -p`, run on the user's own login. API-key variables are removed from
the environment, so a key left in a shell is never used by accident. The subprocess is behind a
runner, so tests never start one."""

from __future__ import annotations

import asyncio
import json
import os
import subprocess
from collections.abc import Callable, Mapping
from dataclasses import dataclass
from typing import Any

from aag.ports.model import ModelError, ModelRefused, ModelReply, ModelRequest

STRIPPED_ENV = ("ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN")
DEFAULT_MODEL = "sonnet"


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
        raise ModelError(f"claude timed out after {timeout_s:g} s") from exc
    except OSError as exc:
        raise ModelError(f"claude could not start: {exc}") from exc
    return RunOutput(done.returncode, done.stdout, done.stderr)


class ClaudeCli:
    def __init__(
        self,
        model: str = DEFAULT_MODEL,
        *,
        binary: str = "claude",
        runner: Runner = subprocess_runner,
        environ: Mapping[str, str] | None = None,
    ) -> None:
        self.model, self.binary, self._runner = model, binary, runner
        self._environ = environ

    def argv(self, system: str, schema: dict[str, Any] | None = None) -> list[str]:
        argv = [
            self.binary, "-p", "--output-format", "json", "--model", self.model, "--tools", "",
            "--strict-mcp-config", "--setting-sources", "", "--no-session-persistence",
            "--system-prompt", system,
        ]  # fmt: skip
        if schema is not None:  # the CLI checks the answer against it and reports it as `structured_output`
            argv += ["--json-schema", json.dumps(schema)]
        return argv

    async def complete(self, request: ModelRequest) -> ModelReply:
        system = request.system
        if request.schema is not None:
            system += "\n\nThe answer must match this JSON schema:\n" + json.dumps(request.schema)
        source = os.environ if self._environ is None else self._environ
        env = {k: v for k, v in source.items() if k not in STRIPPED_ENV}
        result = await asyncio.to_thread(
            self._runner, self.argv(system, request.schema), request.prompt, env, request.timeout_s
        )
        return self._reply(result)

    def _reply(self, result: RunOutput) -> ModelReply:
        if refused(result.stdout):
            raise ModelRefused("the model refused to answer")
        if result.returncode != 0:
            detail = (result.stderr or result.stdout).strip()[:500]
            raise ModelError(f"claude exited {result.returncode}: {detail}")
        try:
            envelope: Any = json.loads(result.stdout)
        except json.JSONDecodeError as exc:
            raise ModelError(f"claude output is not JSON: {result.stdout[:200]!r}") from exc
        if not isinstance(envelope, dict) or envelope.get("is_error"):
            raise ModelError(f"claude reported an error: {str(envelope)[:500]}")
        raw_usage = envelope.get("usage")
        usage: dict[str, Any] = raw_usage if isinstance(raw_usage, dict) else {}
        return ModelReply(
            text=answer_text(envelope),
            model=f"claude-cli:{self.model}",
            input_tokens=int(usage.get("input_tokens") or 0),
            output_tokens=int(usage.get("output_tokens") or 0),
        )


def refused(stdout: str) -> bool:
    """Whether claude's JSON envelope reports that the model refused (stop_reason "refusal")."""
    try:
        envelope = json.loads(stdout)
    except json.JSONDecodeError:
        return False
    return isinstance(envelope, dict) and envelope.get("stop_reason") == "refusal"


def answer_text(envelope: dict[str, Any]) -> str:
    """The answer: the schema-checked `structured_output` when claude -p reports one, else `result`."""
    structured = envelope.get("structured_output")
    if structured is not None:
        return json.dumps(structured)
    return str(envelope.get("result", ""))
