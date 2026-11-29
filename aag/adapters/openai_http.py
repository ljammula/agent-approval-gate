"""The model port over an OpenAI-compatible chat endpoint (a llama.cpp-style server on the owner's own
network). It needs no key. The request carries the system and user messages and, when there is a
schema, a `json_schema` response format. The tier is ignored: one model answers every step. The HTTP
call is behind a transport, so tests never open a socket.
"""

from __future__ import annotations

import asyncio
import json
import os
import urllib.error
import urllib.request
from collections.abc import Callable, Mapping
from typing import Any

from aag.ports.model import ModelError, ModelReply, ModelRequest

URL_ENV = "AAG_LOCAL_URL"
HOST_ENV = "AI_STACK_HOST"
HOST_PORT = 8080
MAX_TOKENS = 4096
SCHEMA_NAME = "answer"
KIND = "local-http"

Transport = Callable[[str, dict[str, Any], float], dict[str, Any]]


def urllib_transport(url: str, body: dict[str, Any], timeout_s: float) -> dict[str, Any]:
    http_request = urllib.request.Request(
        url, data=json.dumps(body).encode(), headers={"Content-Type": "application/json"}, method="POST"
    )
    try:
        with urllib.request.urlopen(http_request, timeout=timeout_s) as response:  # noqa: S310
            payload: Any = json.load(response)
    except urllib.error.HTTPError as exc:
        raise ModelError(f"local model answered HTTP {exc.code}") from exc
    except TimeoutError as exc:
        raise ModelError(f"local model timed out after {timeout_s:g} s") from exc
    except (urllib.error.URLError, OSError, json.JSONDecodeError) as exc:
        raise ModelError(f"local model call failed: {exc}") from exc
    if not isinstance(payload, dict):
        raise ModelError("local model returned a non-object body")
    return payload


def base_url(environ: Mapping[str, str] | None = None) -> str:
    """AAG_LOCAL_URL, else the AI_STACK_HOST on port 8080; neither set is a setting error."""
    source = os.environ if environ is None else environ
    if source.get(URL_ENV):
        return source[URL_ENV].rstrip("/")
    if source.get(HOST_ENV):
        return f"http://{source[HOST_ENV]}:{HOST_PORT}/v1"
    raise ValueError(f"{KIND} needs {URL_ENV} (an OpenAI-compatible base URL) or {HOST_ENV} set")


class OpenAiHttp:
    def __init__(
        self,
        model: str,
        *,
        url: str | None = None,
        transport: Transport = urllib_transport,
        environ: Mapping[str, str] | None = None,
    ) -> None:
        if not model:
            raise ValueError(f"AAG_MODEL {KIND}:<model-id> needs a model id")
        self.model, self._transport = model, transport
        self.url = url if url is not None else base_url(environ)

    def body(self, request: ModelRequest) -> dict[str, Any]:
        body: dict[str, Any] = {
            "model": self.model,
            "messages": [
                {"role": "system", "content": request.system},
                {"role": "user", "content": request.prompt},
            ],
            "max_tokens": MAX_TOKENS,
        }
        if request.schema is not None:
            body["response_format"] = {
                "type": "json_schema",
                "json_schema": {"name": SCHEMA_NAME, "schema": request.schema},
            }
        return body

    async def complete(self, request: ModelRequest) -> ModelReply:
        endpoint = self.url + "/chat/completions"
        payload = await asyncio.to_thread(self._transport, endpoint, self.body(request), request.timeout_s)
        return self._reply(payload)

    def _reply(self, payload: dict[str, Any]) -> ModelReply:
        text = _content(payload)
        if not text:
            raise ModelError("local model returned no content")
        usage = payload.get("usage")
        usage = usage if isinstance(usage, dict) else {}
        details = usage.get("prompt_tokens_details")
        cached = details.get("cached_tokens") if isinstance(details, dict) else 0
        return ModelReply(
            text=text,
            model=f"{KIND}:{self.model}",
            input_tokens=max(int(usage.get("prompt_tokens") or 0) - int(cached or 0), 0),
            output_tokens=int(usage.get("completion_tokens") or 0),
        )


def _content(payload: dict[str, Any]) -> str:
    choices = payload.get("choices")
    if not isinstance(choices, list) or not choices or not isinstance(choices[0], dict):
        return ""
    message = choices[0].get("message")
    content = message.get("content") if isinstance(message, dict) else None
    return content if isinstance(content, str) else ""
