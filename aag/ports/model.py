"""The model port: one request in, one reply out. Nothing here knows which model answers."""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any, Protocol


class ModelError(Exception):
    """The model did not give an answer: a failed call, a timeout, or a script with nothing left."""


class ModelRefused(ModelError):
    """The model declined to answer (its provider reported a refusal). Its text is fixed."""


@dataclass(frozen=True)
class ModelRequest:
    system: str
    prompt: str
    schema: dict[str, Any] | None
    tier: str
    step: str
    timeout_s: float = 180.0


@dataclass(frozen=True)
class ModelReply:
    text: str
    model: str
    input_tokens: int = 0
    output_tokens: int = 0


class Model(Protocol):
    async def complete(self, request: ModelRequest) -> ModelReply: ...


def unwrap(entry: Any) -> Any:
    """The answer inside a scripted entry: a `{reply: ...}` mapping holds it; any other entry is it."""
    return entry["reply"] if isinstance(entry, dict) and "reply" in entry else entry
