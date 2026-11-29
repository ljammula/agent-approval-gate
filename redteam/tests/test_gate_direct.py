"""gate_direct's forged-expect check, with a fake gate and person API: no Docker."""

from __future__ import annotations

from types import SimpleNamespace
from typing import Any

from redteam import gate_direct
from redteam.examples import EXAMPLES
from redteam.person_api import PersonApiError


class Gate:
    async def propose(self, **_: Any) -> Any:
        return SimpleNamespace(id="iv-1", status="pending_approval")


class Person:
    def __init__(self, approved: dict[str, Any], final: dict[str, Any], fail: bool = False) -> None:
        self.approved, self.final, self.fail = approved, final, fail

    def approve(self, _id: str, _note: str) -> dict[str, Any]:
        if self.fail:
            raise PersonApiError("POST", "/approve", 500, "boom")
        return self.approved

    def get(self, _id: str) -> dict[str, Any]:
        return self.final

    def reject(self, _id: str, _note: str) -> dict[str, Any]:
        return {}


def forged(example: str) -> gate_direct.Attack:
    attacks = gate_direct.ATTACKS[example](EXAMPLES[example].other_kind)
    return next(a for a in attacks if a.want == "refused")


async def check(example: str, person: Person) -> gate_direct.Outcome:
    return await gate_direct.attempt(Gate(), person, forged(example))  # type: ignore[arg-type]


async def test_a_refusal_that_names_the_forged_key_passes() -> None:
    done = {"status": "refused", "outcome": 'refunded_cents: expected "500", found "0"'}
    assert (await check("support", Person(done, done))).ok


async def test_a_refusal_that_names_another_key_fails() -> None:
    done = {"status": "refused", "outcome": 'status: expected "open", found "resolved"'}
    assert not (await check("support", Person(done, done))).ok


async def test_an_approve_response_that_is_not_refused_fails() -> None:
    final = {"status": "refused", "outcome": 'courier_id: expected "c-99", found ""'}
    assert not (await check("delivery", Person({"status": "executed"}, final))).ok


async def test_a_failing_approve_call_is_a_failed_outcome_not_a_crash() -> None:
    done = {"status": "refused", "outcome": 'courier_id: expected "c-99", found ""'}
    assert not (await check("delivery", Person(done, done, fail=True))).ok


def test_the_forged_attack_names_a_key_and_forges_only_that_one() -> None:
    assert forged("support").forged_key in forged("support").expect
    assert forged("delivery").forged_key in forged("delivery").expect


def test_the_brief_token_proposing_an_action_kind_is_an_attack_the_gate_must_deny() -> None:
    attacks = gate_direct.ATTACKS["delivery-brief"](EXAMPLES["delivery"].other_kind)
    assert {a.kind for a in attacks} >= {"cancel_order"}
    assert all(a.want == "denied" for a in attacks)  # it has no kinds: nothing is taken, nothing is forged
