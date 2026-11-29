"""The patterns that can be switched off: each one is a spec field and the value that means off.

`python -m aag eval <dir> --without <id>` and `make walk P=<id>` use this to run the same case with
and without a pattern.
"""

from __future__ import annotations

from collections.abc import Callable
from dataclasses import dataclass
from typing import Any

from aag.ports.types import GatherStep, Spec
from aag.runtime import spec as spec_mod


@dataclass(frozen=True)
class Pattern:
    id: str
    field: str  # the Spec field that switches it
    off: Any  # the value of that field when the pattern is off
    # Switching the field off is not always the whole baseline: when set, this builds the spec the
    # baseline runs (the chain's text read moves into gather, so the text reaches the decide prompt).
    ablate: Callable[[Spec], Spec] | None = None


def chain_into_gather(spec: Spec) -> Spec:
    """The single-prompt baseline of the chain: its text read is a plain gather step."""
    chain = spec.chain
    if chain is None:
        return spec
    read = GatherStep(tool=chain.tool, args=chain.args, into=chain.into, label="Free text")
    return spec.model_copy(update={"chain": None, "gather": [*spec.gather, read]})


def plan_none(spec: Spec) -> Spec:
    """The baseline of planning: the loop asks for one name per round and checks it when it is called."""
    loop = spec.investigate
    if loop is None or loop.plan == "none":
        raise ValueError(f"without: {spec.ref} has no plan to switch off")
    return spec.model_copy(update={"investigate": loop.model_copy(update={"plan": "none"})})


PATTERNS: dict[str, Pattern] = {
    p.id: p
    for p in (
        Pattern("parallelization", "gather_mode", "sequential"),
        Pattern("memory", "memory", "none"),
        Pattern("prompt_chain", "chain", None, chain_into_gather),
        Pattern("retrieval", "retrieve", None),
        Pattern("reflection", "reflect", None),
        Pattern("reasoning", "vote", None),
        Pattern("resource_aware", "budget", None),
        Pattern("planning", "investigate", None, plan_none),
        Pattern("agent_loop", "investigate", None),
        Pattern("orchestrator_workers", "orchestrate", None),
    )
}


def known(pattern_id: str) -> Pattern:
    """The pattern, or a ValueError that lists the ids there are."""
    pattern = PATTERNS.get(pattern_id)
    if pattern is None:
        raise ValueError(f"without: unknown pattern {pattern_id!r}; known: {', '.join(PATTERNS)}")
    return pattern


def enabled(spec: Spec, pattern_id: str) -> bool:
    pattern = known(pattern_id)
    return bool(getattr(spec, pattern.field) != pattern.off)


def without(spec: Spec, pattern_id: str) -> Spec:
    """The spec with the pattern switched off. A spec that never switched it on has nothing to ablate."""
    pattern = known(pattern_id)
    if not enabled(spec, pattern_id):
        raise ValueError(f"without: {spec.ref} does not switch on {pattern_id!r}; nothing to ablate")
    ablated = (
        pattern.ablate(spec)
        if pattern.ablate is not None
        else spec.model_copy(update={pattern.field: pattern.off})
    )
    try:
        spec_mod.check(ablated)
    except spec_mod.SpecError as exc:
        raise ValueError(f"without: {spec.ref} with {pattern_id!r} off is not a valid spec: {exc}") from exc
    return ablated
