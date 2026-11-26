"""A model that answers from a list, in sequence. Running out is an error, never a repeat."""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any

import yaml

from agents.ports.model import ModelError, ModelReply, ModelRequest


class ScriptedModel:
    """Each entry is a string (sent as is), a mapping (sent as JSON) or {fault: model_error}."""

    def __init__(self, entries: list[Any]) -> None:
        self._entries = list(entries)
        self.requests: list[ModelRequest] = []

    @classmethod
    def from_file(cls, path: Path) -> ScriptedModel:
        raw = yaml.safe_load(path.read_text())
        answers = raw.get("answers") if isinstance(raw, dict) else raw
        if not isinstance(answers, list):
            raise ValueError(f"{path}: expected a list of answers, or a mapping with `answers:`")
        return cls(answers)

    async def complete(self, request: ModelRequest) -> ModelReply:
        self.requests.append(request)
        if not self._entries:
            raise ModelError(f"the script has no answer left for step {request.step!r}")
        entry = self._entries.pop(0)
        if isinstance(entry, dict) and "fault" in entry:
            raise ModelError(f"scripted fault: {entry['fault']}")
        text = entry if isinstance(entry, str) else json.dumps(entry)
        return ModelReply(text=text, model="scripted")
