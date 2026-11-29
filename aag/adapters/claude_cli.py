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


def parse_setting(setting: str) -> tuple[str, dict[str, str]]:
    """The model and the tier map a `claude-cli:<setting>` names: `sonnet` is one model for every
    tier; `small=haiku,large=sonnet` maps each tier to a model (a tier not listed uses the default)."""
    if "=" not in setting:
        return setting or DEFAULT_MODEL, {}
    tiers: dict[str, str] = {}
    for pair in setting.split(","):
        tier, _, model = pair.partition("=")
        if not tier.strip() or not model.strip():
            raise ValueError(f"claude-cli tiers {setting!r}: use <tier>=<model>,<tier>=<model>")
        tiers[tier.strip()] = model.strip()
    return DEFAULT_MODEL, tiers


class ClaudeCli:
    def __init__(
        self,
        model: str = DEFAULT_MODEL,
        *,
        tiers: Mapping[str, str] | None = None,
        binary: str = "claude",
        runner: Runner = subprocess_runner,
        environ: Mapping[str, str] | None = None,
    ) -> None:
        self.model, self.binary, self._runner = model, binary, runner
        self.tiers = dict(tiers or {})
        self._environ = environ

    def model_for(self, tier: str) -> str:
        """The model a request's tier runs on. With a tier map every tier must be in it: a tier the map
        lacks is a setting that does not fit the spec, not a reason to run some other model."""
        if self.tiers and tier not in self.tiers:
            raise ModelError(f"tier {tier!r} is not in the tier map {sorted(self.tiers)}; fix AAG_MODEL")
        return self.tiers.get(tier, self.model)

    def unmapped(self, tiers: set[str]) -> list[str]:
        """The tiers a spec uses that the map lacks (none when there is no map)."""
        return sorted(t for t in tiers if self.tiers and t not in self.tiers)

    def argv(self, system: str, schema: dict[str, Any] | None = None, model: str | None = None) -> list[str]:
        argv = [
            self.binary, "-p", "--output-format", "json", "--model", model or self.model, "--tools", "",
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
        model = self.model_for(request.tier)
        result = await asyncio.to_thread(
            self._runner, self.argv(system, request.schema, model), request.prompt, env, request.timeout_s
        )
        return self._reply(result, model)

    def _reply(self, result: RunOutput, model: str | None = None) -> ModelReply:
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
            model=f"claude-cli:{model or self.model}",
            input_tokens=input_tokens(usage),
            output_tokens=int(usage.get("output_tokens") or 0),
        )


def input_tokens(usage: dict[str, Any]) -> int:
    """The input tokens the call paid full price for. The envelope's `input_tokens` is only the part after
    the last cache breakpoint (2 for a 1,000-token call); the CLI's own system prompt and the prompt are
    under `cache_creation_input_tokens`. `cache_read_input_tokens` is re-use of an earlier call's cache,
    cheap, and left out so a task that repeats a prompt (a vote) is not counted several times over."""
    keys = ("input_tokens", "cache_creation_input_tokens")
    return sum(int(usage.get(key) or 0) for key in keys)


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
