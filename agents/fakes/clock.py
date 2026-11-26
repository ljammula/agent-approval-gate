"""A clock that moves only when told: each now() advances it a millisecond, sleep() records."""

from __future__ import annotations

from datetime import UTC, datetime, timedelta


class FakeClock:
    def __init__(self, start: datetime | None = None, tick_ms: int = 1) -> None:
        self._now = start or datetime(2026, 11, 26, 10, 0, 0, tzinfo=UTC)
        self._tick = timedelta(milliseconds=tick_ms)
        self.sleeps: list[float] = []

    def now(self) -> datetime:
        current = self._now
        self._now += self._tick
        return current

    async def sleep(self, seconds: float) -> None:
        self.sleeps.append(seconds)
        self._now += timedelta(seconds=seconds)
