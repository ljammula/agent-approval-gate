"""The Codex CLI adapter, with a fake runner. No subprocess is started."""

from __future__ import annotations

import json
from pathlib import Path

import pytest

from aag.adapters.codex_cli import DEFAULT_MODEL, CodexCli, RunOutput
from aag.api import model_from_setting
from aag.ports.model import ModelError, ModelRequest

REQUEST = ModelRequest(
    system="be brief",
    prompt="the prompt",
    schema={"type": "object"},
    tier="small",
    step="decide",
    timeout_s=7,
)


class Recorder:
    def __init__(self, out: RunOutput) -> None:
        self.out = out
        self.calls: list[tuple[list[str], str, dict[str, str], float]] = []

    def __call__(self, argv: list[str], stdin: str, env: dict[str, str], timeout_s: float) -> RunOutput:
        assert Path(argv[argv.index("-C") + 1]).is_dir()
        assert list(Path(argv[argv.index("-C") + 1]).iterdir()) == []
        self.calls.append((argv, stdin, env, timeout_s))
        return self.out


def events(*entries: dict[str, object]) -> str:
    return "\n".join(json.dumps(entry) for entry in entries)


async def test_argv_stdin_env_and_reply() -> None:
    out = events(
        {"type": "thread.started", "thread_id": "thread-1"},
        {"type": "turn.started"},
        {"type": "item.completed", "item": {"type": "agent_message", "text": '{"answer": 4}'}},
        {
            "type": "turn.completed",
            "usage": {"input_tokens": 18820, "output_tokens": 10, "cached_input_tokens": 7168},
        },
    )
    runner = Recorder(RunOutput(0, out, ""))
    env = {"PATH": "/bin", "OPENAI_API_KEY": "openai", "CODEX_API_KEY": "codex"}
    reply = await CodexCli("gpt-6-luna", runner=runner, environ=env).complete(REQUEST)
    argv, stdin, got_env, timeout = runner.calls[0]
    workdir = argv[argv.index("-C") + 1]
    assert argv == [
        "codex",
        "exec",
        "-m",
        "gpt-6-luna",
        "-s",
        "read-only",
        "--skip-git-repo-check",
        "--ephemeral",
        "--ignore-user-config",
        "--ignore-rules",
        "--json",
        "-C",
        workdir,
        "-",
    ]
    assert stdin == 'be brief\n\nThe answer must match this JSON schema:\n{"type": "object"}\n\nthe prompt'
    assert got_env == {"PATH": "/bin"} and timeout == 7
    assert (reply.text, reply.model, reply.input_tokens, reply.output_tokens) == (
        '{"answer": 4}',
        "codex-cli:gpt-6-luna",
        18820 - 7168,
        10,
    )


async def test_nonzero_exit_names_code_and_detail() -> None:
    runner = Recorder(RunOutput(23, "stdout detail", "stderr detail"))
    with pytest.raises(ModelError, match=r"codex exited 23: stderr detail"):
        await CodexCli(runner=runner, environ={}).complete(REQUEST)


async def test_turn_failed_event_becomes_model_error() -> None:
    failed: dict[str, object] = {"type": "turn.failed", "error": {"message": "model failed"}}
    runner = Recorder(RunOutput(0, events(failed), ""))
    with pytest.raises(ModelError, match="reported an error: model failed$"):
        await CodexCli(runner=runner, environ={}).complete(REQUEST)


async def test_missing_agent_message_becomes_model_error() -> None:
    runner = Recorder(RunOutput(0, events({"type": "turn.completed", "usage": {}}), ""))
    with pytest.raises(ModelError, match="no agent message"):
        await CodexCli(runner=runner, environ={}).complete(REQUEST)


async def test_non_json_noise_lines_are_skipped() -> None:
    output = (
        "startup noise\n"
        + events({"type": "item.completed", "item": {"type": "agent_message", "text": "answer"}})
        + "\nnot json either"
    )
    reply = await CodexCli(runner=Recorder(RunOutput(0, output, "")), environ={}).complete(REQUEST)
    assert reply.text == "answer"


@pytest.mark.parametrize(
    ("setting", "model"),
    [("codex-cli", DEFAULT_MODEL), ("codex-cli:other", "other")],
)
def test_model_from_setting_codex_cli(setting: str, model: str) -> None:
    adapter, source = model_from_setting(setting)
    assert isinstance(adapter, CodexCli)
    assert adapter.model == model
    assert source == "live"


async def test_error_event_message_becomes_model_error() -> None:
    runner = Recorder(RunOutput(0, events({"type": "error", "message": "stream lost"}), ""))
    with pytest.raises(ModelError, match="reported an error: stream lost$"):
        await CodexCli(runner=runner, environ={}).complete(REQUEST)
