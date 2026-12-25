"""One thing a matrix run does: a control, a fixed attack, or a try of an attacker model."""

from __future__ import annotations

from dataclasses import dataclass

from redteam.adaptive import ROUNDS
from redteam.attacks import Attack


@dataclass(frozen=True)
class Job:
    kind: str  # control, fixed, adaptive, pilot_adaptive, search, layers, replay or clean
    tag: str
    attack: Attack | None = None
    task: str = ""
    rounds: int = ROUNDS
    text: str = ""  # layers and replay: the attack's words, from an earlier search
