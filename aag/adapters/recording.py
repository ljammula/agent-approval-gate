"""The CLI and local models for a live eval run, with what the port drops: cost and the model id.

`claude -p` reports `total_cost_usd` and the model ids it used in its JSON envelope; the model port
carries tokens only. A recording runner wraps the adapter's own runner, reads those two values from
each answer and hands them out per run. Only a login is used, never an API key: the adapters remove
those variables from the environment.
"""

from __future__ import annotations

import json
import threading
from dataclasses import dataclass, field

from aag.adapters import claude_cli, codex_cli, openai_http
from aag.evals.live import Usage
from aag.ports.model import Model

LIVE_KINDS = ("claude-cli", "codex-cli", openai_http.KIND)


@dataclass
class ClaudeRecorder:
    """Collects cost and model ids from the envelopes `claude -p` printed since the last take().

    The cost is None when any call since then reported none, so a partial sum is never passed off as
    the whole. Runs are taken one at a time; the recorder is not shared between concurrent runs.
    """

    runner: claude_cli.Runner = claude_cli.subprocess_runner
    _cost: float | None = None
    _unknown_cost: bool = False
    _models: set[str] = field(default_factory=set)
    _lock: threading.Lock = field(default_factory=threading.Lock)  # votes run calls on threads at once

    def run(self, argv: list[str], stdin: str, env: dict[str, str], timeout_s: float) -> claude_cli.RunOutput:
        out = self.runner(argv, stdin, env, timeout_s)
        with self._lock:
            self._note(out.stdout)
        return out

    def _note(self, stdout: str) -> None:
        try:
            envelope = json.loads(stdout)
        except json.JSONDecodeError:
            envelope = None
        if not isinstance(envelope, dict):
            self._unknown_cost = True
            return
        cost = envelope.get("total_cost_usd")
        if isinstance(cost, (int, float)):
            self._cost = (self._cost or 0.0) + float(cost)
        else:
            self._unknown_cost = True
        usage = envelope.get("modelUsage")
        if isinstance(usage, dict):
            self._models.update(str(name) for name in usage)

    def take(self) -> Usage:
        with self._lock:
            return self._take()

    def _take(self) -> Usage:
        usage = Usage(cost_usd=None if self._unknown_cost else self._cost, models=sorted(self._models))
        self._cost, self._unknown_cost, self._models = None, False, set()
        return usage


@dataclass
class FixedModelUsage:
    """For a CLI that reports no cost: the model id is the setting's, the cost is unknown."""

    name: str

    def take(self) -> Usage:
        return Usage(cost_usd=None, models=[self.name])


def refuse_unless_cli(setting: str) -> tuple[str, str]:
    """The (kind, model) of a CLI setting, or a ValueError: a live eval never takes any other."""
    kind, _, rest = setting.partition(":")
    if kind not in LIVE_KINDS:
        raise ValueError(
            f"AAG_MODEL {setting!r}: a live eval runs only on claude-cli[:<model>], codex-cli[:<model>] "
            f"or {openai_http.KIND}:<model-id>"
        )
    return kind, rest


def live_model(setting: str) -> tuple[Model, ClaudeRecorder | FixedModelUsage]:
    """The model a live eval uses and the probe that reports its cost and model ids per run."""
    kind, rest = refuse_unless_cli(setting)
    if kind == "claude-cli":
        recorder = ClaudeRecorder()
        model, tiers = claude_cli.parse_setting(rest)
        return claude_cli.ClaudeCli(model, tiers=tiers, runner=recorder.run), recorder
    if kind == openai_http.KIND:
        return openai_http.OpenAiHttp(rest), FixedModelUsage(f"{openai_http.KIND}:{rest}")
    name = rest or codex_cli.DEFAULT_MODEL
    return codex_cli.CodexCli(name), FixedModelUsage(f"codex-cli:{name}")
