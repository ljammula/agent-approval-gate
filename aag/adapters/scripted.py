"""A model that answers from a list, in sequence. Running out is an error, never a repeat."""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any

import yaml

from aag.ports.model import ModelError, ModelReply, ModelRequest, unwrap


class ScriptedModel:
    """Each entry is a string (sent as is), a mapping (sent as JSON) or {fault: model_error}.

    A mapping with `reply` is an answer with details: `{reply: <string or mapping>, input_tokens: n,
    output_tokens: n, step: <name>}`. The tokens are what the reply reports (0 when left out), which is
    what a token cap counts; `step`, when given, must be the step the request is for, so a script
    that is out of sequence fails at once.
    """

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
        if isinstance(entry, dict) and "reply" in entry:
            want = entry.get("step")
            if want is not None and want != request.step:
                raise ModelError(f"the script's next answer is for step {want!r}, asked for {request.step!r}")
        answer = unwrap(entry)
        details = entry if isinstance(entry, dict) and "reply" in entry else {}
        return ModelReply(
            text=answer if isinstance(answer, str) else json.dumps(answer),
            model="scripted",
            input_tokens=int(details.get("input_tokens", 0)),
            output_tokens=int(details.get("output_tokens", 0)),
        )
