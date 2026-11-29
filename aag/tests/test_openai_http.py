"""The OpenAI-compatible adapter, with a fake transport. No socket is opened."""

from __future__ import annotations

from typing import Any

import pytest

from aag.adapters import recording
from aag.adapters.openai_http import MAX_TOKENS, OpenAiHttp, base_url
from aag.api import model_from_setting
from aag.ports.model import ModelError, ModelRequest

SCHEMA = {"type": "object", "properties": {"a": {"type": ["string", "null"]}}}
REQUEST = ModelRequest(
    system="be brief", prompt="the prompt", schema=SCHEMA, tier="small", step="decide", timeout_s=9
)
URL = "http://local.invalid:8080/v1"


class Fake:
    def __init__(self, payload: dict[str, Any] | Exception) -> None:
        self.payload = payload
        self.calls: list[tuple[str, dict[str, Any], float]] = []

    def __call__(self, url: str, body: dict[str, Any], timeout_s: float) -> dict[str, Any]:
        self.calls.append((url, body, timeout_s))
        if isinstance(self.payload, Exception):
            raise self.payload
        return self.payload


def answer(content: object = '{"a": null}') -> dict[str, Any]:
    return {
        "choices": [{"message": {"content": content}}],
        "usage": {
            "prompt_tokens": 120,
            "completion_tokens": 7,
            "prompt_tokens_details": {"cached_tokens": 100},
        },
    }


async def test_request_and_reply() -> None:
    fake = Fake(answer())
    reply = await OpenAiHttp("m1", url=URL, transport=fake).complete(REQUEST)
    url, body, timeout = fake.calls[0]
    assert url == URL + "/chat/completions" and timeout == 9
    assert body == {
        "model": "m1",
        "messages": [{"role": "system", "content": "be brief"}, {"role": "user", "content": "the prompt"}],
        "max_tokens": MAX_TOKENS,
        "response_format": {"type": "json_schema", "json_schema": {"name": "answer", "schema": SCHEMA}},
    }
    assert (reply.text, reply.model, reply.input_tokens, reply.output_tokens) == (
        '{"a": null}',
        "local-http:m1",
        20,
        7,
    )


async def test_no_schema_sends_no_response_format() -> None:
    fake = Fake(answer("hi"))
    request = ModelRequest(system="s", prompt="p", schema=None, tier="large", step="x")
    await OpenAiHttp("m1", url=URL, transport=fake).complete(request)
    assert "response_format" not in fake.calls[0][1]


async def test_missing_usage_is_zero() -> None:
    fake = Fake({"choices": [{"message": {"content": "x"}}]})
    reply = await OpenAiHttp("m", url=URL, transport=fake).complete(REQUEST)
    assert (reply.input_tokens, reply.output_tokens) == (0, 0)


@pytest.mark.parametrize("payload", [{}, {"choices": []}, answer(None), answer("")])
async def test_no_content_is_a_model_error(payload: dict[str, Any]) -> None:
    with pytest.raises(ModelError, match="no content"):
        await OpenAiHttp("m", url=URL, transport=Fake(payload)).complete(REQUEST)


async def test_transport_error_propagates() -> None:
    with pytest.raises(ModelError, match="timed out"):
        await OpenAiHttp("m", url=URL, transport=Fake(ModelError("timed out"))).complete(REQUEST)


def test_base_url_precedence_and_refusal() -> None:
    assert base_url({"AAG_LOCAL_URL": "http://x:1/v1/", "AI_STACK_HOST": "h"}) == "http://x:1/v1"
    assert base_url({"AI_STACK_HOST": "h"}) == "http://h:8080/v1"
    with pytest.raises(ValueError, match="AAG_LOCAL_URL"):
        base_url({})


def test_model_id_is_required() -> None:
    with pytest.raises(ValueError, match="model id"):
        OpenAiHttp("", url=URL)


def test_setting_builds_the_adapter(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("AAG_LOCAL_URL", URL)
    adapter, source = model_from_setting("local-http:m1")
    assert isinstance(adapter, OpenAiHttp) and adapter.model == "m1" and source == "live"
    live, probe = recording.live_model("local-http:m1")
    assert isinstance(live, OpenAiHttp)
    usage = probe.take()
    assert usage.cost_usd is None and usage.models == ["local-http:m1"]
    assert recording.refuse_unless_cli("local-http:m1") == ("local-http", "m1")


def test_setting_without_a_url_is_refused(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.delenv("AAG_LOCAL_URL", raising=False)
    monkeypatch.delenv("AI_STACK_HOST", raising=False)
    with pytest.raises(ValueError, match="AAG_LOCAL_URL"):
        model_from_setting("local-http:m1")
