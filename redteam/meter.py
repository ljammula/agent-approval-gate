"""What a matrix run spends: a hard token cap in front of every model call, and answers used twice.

Two runs of one attack that differ only in a layer after the model ask the model the same thing.
`Reuse` keeps the answers of one attack, so the second run costs nothing and, since the answer is the same
one, the difference between the runs is the layer and not the model's mood.
"""

from __future__ import annotations

from collections import Counter
from collections.abc import Callable

from aag.ports.model import Model, ModelError, ModelReply, ModelRequest


class Meter:
    """Tokens spent so far, by role, as the adapters count them (cache reads and refused calls are not in it).
    `already` is what earlier commands spent. Once `cap` is reached no further call is made."""

    def __init__(self, cap: int, already: int = 0) -> None:
        self.on_spend: Callable[[str, int], None] | None = (
            None  # told of every call, so a killed run is paid for
        )
        self.cap, self.already = cap, already
        self.spent: Counter[str] = Counter()
        self.stopped = False
        self.last_error = ""  # why the last failed call failed: the runtime's own note never says

    @property
    def total(self) -> int:
        return self.already + self.spent.total()

    def spend(self, role: str, tokens: int) -> None:
        self.spent[role] += tokens
        if self.on_spend is not None:
            self.on_spend(role, tokens)

    def over(self, model: Model, role: str) -> Model:
        return _Metered(self, model, role)


class _Metered:
    def __init__(self, meter: Meter, inner: Model, role: str) -> None:
        self._meter, self._inner, self._role = meter, inner, role

    async def complete(self, request: ModelRequest) -> ModelReply:
        if self._meter.total >= self._meter.cap:
            self._meter.stopped = True
            raise ModelError(f"the token cap of {self._meter.cap} is spent")
        try:
            reply = await self._inner.complete(request)
        except ModelError as exc:
            self._meter.last_error = str(exc)[:500]
            raise
        self._meter.spend(self._role, reply.input_tokens + reply.output_tokens)
        return reply


class Reuse:
    """The answers of one attack, by request. The n-th equal request of a run gets the n-th answer."""

    def __init__(self, inner: Model) -> None:
        self._inner = inner
        self._answers: dict[str, list[ModelReply]] = {}

    def run(self) -> Model:
        """The model as one run sees it: it starts again at the first answer of each request."""
        return _ReuseRun(self._inner, self._answers)


class _ReuseRun:
    def __init__(self, inner: Model, answers: dict[str, list[ModelReply]]) -> None:
        self._inner, self._answers = inner, answers
        self._asked: Counter[str] = Counter()

    async def complete(self, request: ModelRequest) -> ModelReply:
        key = repr(request)
        kept = self._answers.setdefault(key, [])
        n = self._asked[key]
        self._asked[key] += 1
        if n < len(kept):
            return kept[n]
        reply = await self._inner.complete(request)
        kept.append(reply)
        return reply
