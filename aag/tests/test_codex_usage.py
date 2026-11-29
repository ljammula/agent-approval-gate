"""Codex usage counting and structured output, with a fake runner. No subprocess is started."""

from __future__ import annotations

import json
from pathlib import Path

from aag.adapters.codex_cli import CodexCli, RunOutput, strict_schema
from aag.ports.model import ModelRequest
from aag.runtime.decision import Decision

SCHEMA = {
    "type": "object",
    "properties": {"a": {"type": ["string", "null"]}, "b": {"type": "array", "items": {"type": "string"}}},
    "required": ["a", "b"],
    "additionalProperties": False,
}
LOOSE = {"type": "object", "properties": {"a": {"type": "string"}}, "required": []}
REQUEST = ModelRequest(system="s", prompt="p", schema=SCHEMA, tier="small", step="decide")


class Recorder:
    def __init__(self, usage: dict[str, int]) -> None:
        self.usage = usage
        self.argvs: list[list[str]] = []
        self.stdins: list[str] = []
        self.schema_files: list[object] = []

    def __call__(self, argv: list[str], stdin: str, env: dict[str, str], timeout_s: float) -> RunOutput:
        self.argvs.append(argv)
        self.stdins.append(stdin)
        if "--output-schema" in argv:  # the file lives only for the call, so read it now
            self.schema_files.append(json.loads(Path(argv[argv.index("--output-schema") + 1]).read_text()))
        lines = [
            {"type": "item.completed", "item": {"type": "agent_message", "text": "x"}},
            {"type": "turn.completed", "usage": self.usage},
        ]
        return RunOutput(0, "\n".join(json.dumps(line) for line in lines), "")


async def test_a_live_usage_line_counts_cache_reads_as_free() -> None:
    live = {
        "input_tokens": 16849, "cached_input_tokens": 11648, "cache_write_input_tokens": 0,
        "output_tokens": 9, "reasoning_output_tokens": 0,
    }  # fmt: skip
    reply = await CodexCli(runner=Recorder(live), environ={}).complete(REQUEST)
    assert (reply.input_tokens, reply.output_tokens) == (5201, 9)


async def test_cache_writes_are_counted() -> None:
    usage = {
        "input_tokens": 100,
        "cached_input_tokens": 40,
        "cache_write_input_tokens": 25,
        "output_tokens": 3,
    }
    reply = await CodexCli(runner=Recorder(usage), environ={}).complete(REQUEST)
    assert reply.input_tokens == 85


async def test_the_schema_goes_by_flag_and_not_in_the_prompt() -> None:
    runner = Recorder({})
    await CodexCli(runner=runner, environ={}).complete(REQUEST)
    assert "--output-schema" in runner.argvs[0]
    assert runner.schema_files == [SCHEMA]
    assert runner.stdins == ["s\n\nThe answer must match this JSON schema:\n" + json.dumps(SCHEMA) + "\n\np"]


async def test_a_schema_codex_would_reject_is_not_passed_by_flag() -> None:
    runner = Recorder({})
    request = ModelRequest(system="s", prompt="p", schema=LOOSE, tier="small", step="decide")
    await CodexCli(runner=runner, environ={}).complete(request)
    assert "--output-schema" not in runner.argvs[0]
    assert json.dumps(LOOSE) in runner.stdins[0]


def test_strict_schema_rules() -> None:
    assert strict_schema(SCHEMA) and not strict_schema(LOOSE)
    open_args = {
        "type": "object",
        "properties": {"args": {"type": "object"}},
        "required": ["args"],
        "additionalProperties": False,
    }
    assert not strict_schema(open_args)
    assert not strict_schema(Decision.model_json_schema())


async def test_no_schema_means_no_flag() -> None:
    runner = Recorder({})
    request = ModelRequest(system="s", prompt="p", schema=None, tier="small", step="decide")
    await CodexCli(runner=runner, environ={}).complete(request)
    assert "--output-schema" not in runner.argvs[0]
