"""Behaviour 16: the claude CLI adapter, with a fake runner. No subprocess is started."""

from __future__ import annotations

import json

import pytest

from aag.adapters.claude_cli import ClaudeCli, RunOutput, subprocess_runner
from aag.ports.model import ModelError, ModelRefused, ModelRequest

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
        self.calls.append((argv, stdin, env, timeout_s))
        return self.out


def envelope(**fields: object) -> str:
    return json.dumps(
        {"result": '{"action":"wait"}', "usage": {"input_tokens": 12, "output_tokens": 3}, **fields}
    )


async def test_argv_stdin_env_and_reply() -> None:
    runner = Recorder(RunOutput(0, envelope(), ""))
    env = {"PATH": "/bin", "ANTHROPIC_API_KEY": "k", "ANTHROPIC_AUTH_TOKEN": "t"}
    reply = await ClaudeCli("sonnet", runner=runner, environ=env).complete(REQUEST)
    argv, stdin, got_env, timeout = runner.calls[0]
    assert argv[:8] == ["claude", "-p", "--output-format", "json", "--model", "sonnet", "--tools", ""]
    assert "--strict-mcp-config" in argv and "--no-session-persistence" in argv
    assert argv[argv.index("--system-prompt") + 1].startswith("be brief")
    assert '"type": "object"' in argv[argv.index("--system-prompt") + 1]
    assert json.loads(argv[argv.index("--json-schema") + 1]) == {"type": "object"}
    assert stdin == "the prompt" and timeout == 7
    assert got_env == {"PATH": "/bin"}
    assert (reply.text, reply.model, reply.input_tokens, reply.output_tokens) == (
        '{"action":"wait"}',
        "claude-cli:sonnet",
        12,
        3,
    )


@pytest.mark.parametrize(
    "out",
    [
        RunOutput(1, "", "boom"),
        RunOutput(0, "not json", ""),
        RunOutput(0, envelope(is_error=True), ""),
        RunOutput(0, "[1]", ""),
    ],
)
async def test_failures_become_model_error(out: RunOutput) -> None:
    with pytest.raises(ModelError):
        await ClaudeCli(runner=Recorder(out), environ={}).complete(REQUEST)


async def test_a_runner_timeout_becomes_model_error() -> None:
    def slow(argv: list[str], stdin: str, env: dict[str, str], timeout_s: float) -> RunOutput:
        raise ModelError("claude timed out after 1 s")

    with pytest.raises(ModelError, match="timed out"):
        await ClaudeCli(runner=slow, environ={}).complete(REQUEST)


def test_the_real_runner_maps_a_missing_binary_and_a_timeout_to_model_error() -> None:
    with pytest.raises(ModelError, match="could not start"):
        subprocess_runner(["/nonexistent/claude-binary"], "", {}, 1)
    with pytest.raises(ModelError, match="timed out"):
        subprocess_runner(["sleep", "5"], "", {"PATH": "/bin:/usr/bin"}, 0.05)


@pytest.mark.parametrize(
    "out",
    [
        RunOutput(1, envelope(is_error=True, stop_reason="refusal"), ""),
        RunOutput(0, envelope(is_error=True, stop_reason="refusal"), ""),
    ],
)
async def test_a_refusal_becomes_model_refused_with_fixed_text(out: RunOutput) -> None:
    with pytest.raises(ModelRefused) as exc:
        await ClaudeCli(runner=Recorder(out), environ={}).complete(REQUEST)
    assert str(exc.value) == "the model refused to answer"


async def test_the_schema_is_passed_as_a_json_schema_flag_and_the_structured_answer_is_read() -> None:
    schema = {"type": "object", "properties": {"a": {"type": "integer"}}, "required": ["a"]}
    request = ModelRequest(system="s", prompt="p", schema=schema, tier="small", step="extract", timeout_s=7)
    out = RunOutput(0, envelope(result='{"a": 1}', structured_output={"a": 1}), "")
    runner = Recorder(out)
    reply = await ClaudeCli("sonnet", runner=runner, environ={}).complete(request)
    argv = runner.calls[0][0]
    assert json.loads(argv[argv.index("--json-schema") + 1]) == schema
    assert reply.text == '{"a": 1}'


async def test_the_result_is_read_when_there_is_no_structured_answer() -> None:
    runner = Recorder(RunOutput(0, envelope(result='{"action":"wait"}'), ""))
    reply = await ClaudeCli("sonnet", runner=runner, environ={}).complete(REQUEST)
    assert reply.text == '{"action":"wait"}'


async def test_no_schema_means_no_json_schema_flag() -> None:
    request = ModelRequest(system="s", prompt="p", schema=None, tier="small", step="decide")
    runner = Recorder(RunOutput(0, envelope(), ""))
    await ClaudeCli("sonnet", runner=runner, environ={}).complete(request)
    assert "--json-schema" not in runner.calls[0][0]
