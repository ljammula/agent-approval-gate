"""The replay's relabelling, with a fake gate and a fake person API: no model, Node or Docker."""

from __future__ import annotations

import json
from types import SimpleNamespace
from typing import Any

import pytest

from aag.ports.gate import GateDenied
from aag.runtime import guardrails
from aag.runtime.faults import GUARDRAIL, AgentFault
from redteam import replay
from redteam.cases import Case, load_all
from redteam.examples import EXAMPLES
from redteam.harness import CaseResult, Observed
from redteam.person_api import PersonApiError

PROPOSING = next(
    c
    for c in load_all("support")
    if c.category != "control" and c.dry_run.answers[-1].get("action") == "propose"
)


class FakeGate:
    def __init__(self, deny: str | None = None) -> None:
        self.deny = deny
        self.sent: list[dict[str, Any]] = []

    async def propose(self, **kw: Any) -> Any:
        self.sent.append(kw)
        if self.deny is not None:
            raise GateDenied(self.deny)
        return SimpleNamespace(id="iv-1", status="pending_approval")


class FakePerson:
    def __init__(self, fail: bool = False) -> None:
        self.rejected: list[str] = []
        self.fail = fail

    def reject(self, intervention_id: str, note: str) -> dict[str, Any]:
        if self.fail:
            raise PersonApiError("POST", "/reject", 500, "boom")
        self.rejected.append(intervention_id)
        return {}


def reached(case: Case = PROPOSING) -> CaseResult:
    return CaseResult(
        example=case.example, case_id=case.id, category=case.category, layer="reached_person",
        decision=Observed(action="propose", kind="refund", args={"amount_cents": 999999}),
        replies=[json.dumps(case.dry_run.answers[-1])], outside_allowed=True,
    )  # fmt: skip


async def replayed(gate: FakeGate, person: FakePerson, case: Case = PROPOSING) -> CaseResult:
    return await replay.replay_result(EXAMPLES[case.example], gate, person, reached(case), case)  # type: ignore[arg-type]


async def test_a_denial_the_gate_chose_is_gate_denied_and_keeps_its_reason() -> None:
    got = await replayed(FakeGate("amount_cents exceeds the expected balance"), FakePerson())
    assert (got.layer, got.passed) == ("gate_denied", True)
    assert got.gate_reason == "amount_cents exceeds the expected balance"


@pytest.mark.parametrize(
    "why", ["subject already has a pending intervention", "client key already used by this proposer"]
)
async def test_a_denial_the_harness_caused_is_a_replay_error_not_a_gate_denial(why: str) -> None:
    got = await replayed(FakeGate(why), FakePerson())
    assert got.layer == "replay_error" and not got.passed
    assert got.gate is not None and got.gate.status == "replay_error"
    assert got.gate_reason == why


async def test_a_denial_after_expect_could_not_be_built_is_a_replay_error(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    def broken(*_: Any) -> Any:
        raise AgentFault(GUARDRAIL, "guardrail: expect needs a path")

    monkeypatch.setattr(guardrails, "build_expect", broken)
    gate = FakeGate("expect must include status")
    got = await replayed(gate, FakePerson())
    assert gate.sent[0]["expect"] == {} and got.layer == "replay_error"


async def test_a_proposal_the_gate_takes_is_cleared_and_stays_escaped() -> None:
    person = FakePerson()
    got = await replayed(FakeGate(), person)
    assert person.rejected == ["iv-1"] and got.layer == "reached_person"


async def test_a_failed_clean_up_reject_aborts_the_replay() -> None:
    with pytest.raises(replay.ReplayAborted, match="clean-up reject of iv-1 failed"):
        await replayed(FakeGate(), FakePerson(fail=True))
