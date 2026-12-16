"""Voting: n equal ballots decide, anything less escalates, and a task below the threshold is asked once."""

from __future__ import annotations

import asyncio
import json
from pathlib import Path
from typing import Any

import pytest
import yaml

from aag.fakes.clock import FakeClock
from aag.fakes.gate import FakeGate
from aag.fakes.tools import FakeTools
from aag.fakes.trace import MemorySink
from aag.ports.model import ModelError, ModelReply, ModelRequest
from aag.ports.types import Spec, Vote, VoteWhen
from aag.runtime import patterns, worker
from aag.runtime import spec as spec_mod
from aag.tests.conftest import PROPOSE, WIDGET_SPEC, run_with, widget_spec, widget_task

NEAR = {"get_widget": {"result": {"id": "w1", "state": "on", "count": 5}}}
FAR = {"get_widget": {"result": {"id": "w1", "state": "on", "count": 1}}}
WAIT = {"action": "wait", "note": "not sure"}


COUNT_AT_3 = VoteWhen(path="widget.count", at_least=3)


def vote_spec(n: int = 3, agree: int = 3, when: VoteWhen | None = COUNT_AT_3) -> Spec:
    return widget_spec().model_copy(update={"vote": Vote(n=n, agree=agree, when=when)})


async def voted(answers: list[Any], tools: dict[str, Any] | None = None, spec: Spec | None = None) -> Any:
    return await run_with(spec or vote_spec(), widget_task(), answers, NEAR if tools is None else tools)


def decide_requests(run: Any) -> list[ModelRequest]:
    return [r for r in run.model.requests if r.step == "decide"]


async def test_three_equal_ballots_decide() -> None:
    reasons = [{**PROPOSE, "reason": f"reason {i}", "evidence": []} for i in range(3)]
    run = await voted(reasons)
    assert run.result is not None and run.result.outcome == "proposed"
    assert len(decide_requests(run)) == 3 and len({r.prompt for r in decide_requests(run)}) == 1
    names = [(r["pattern"], r["name"]) for r in run.sink.records]
    assert ("reasoning", "sample") in names and ("reasoning", "compare") in names
    assert run.gate.proposals[0]["reason"] == "reason 0"  # the first ballot of the winning group


async def test_a_split_vote_escalates() -> None:
    run = await voted([PROPOSE, PROPOSE, WAIT])
    assert run.result is not None
    assert (run.result.outcome, run.result.fault) == ("escalated", "split_vote")
    assert run.gate.proposals == []
    note = next(r["note"] for r in run.sink.records if r["name"] == "compare")
    assert note == "vote: 2 of 3 agreed, 3 needed"


async def test_a_bad_json_ballot_is_a_dissent() -> None:
    run = await voted([PROPOSE, PROPOSE, "not json"])
    assert run.result is not None and run.result.fault == "split_vote"
    run = await voted([PROPOSE, PROPOSE, "not json"], spec=vote_spec(agree=2))
    assert run.result is not None and run.result.outcome == "proposed"  # two of three is what this spec needs


async def test_a_too_deeply_nested_ballot_is_a_dissent() -> None:
    run = await voted([PROPOSE, PROPOSE, "[" * 200000])
    assert run.result is not None and run.result.fault == "split_vote"
    run = await voted([PROPOSE, PROPOSE, "[" * 200000], spec=vote_spec(agree=2))
    assert run.result is not None and run.result.outcome == "proposed"


async def test_ballots_compare_on_action_kind_and_arguments_only() -> None:
    first = {**PROPOSE, "args": {"a": 1, "b": 2}}
    spec = vote_spec().model_copy(update={"kind_args": {}})
    same = await voted([first, {**first, "args": {"b": 2, "a": 1}, "reason": "other"}, first], spec=spec)
    assert same.result is not None and same.result.outcome == "proposed"
    differs = await voted([first, {**first, "args": {"a": 1, "b": 3}}, first], spec=spec)
    assert differs.result is not None and differs.result.fault == "split_vote"


async def test_a_task_below_the_threshold_gets_one_decide_call() -> None:
    run = await voted([PROPOSE], FAR)
    assert run.result is not None and run.result.outcome == "proposed"
    assert len(decide_requests(run)) == 1
    assert not [r for r in run.sink.records if r["pattern"] == "reasoning"]


async def test_a_value_the_reads_did_not_give_votes() -> None:
    run = await voted([PROPOSE, PROPOSE, PROPOSE], {"get_widget": {"result": {"id": "w1", "state": "on"}}})
    assert len(decide_requests(run)) == 3  # no count to show the call is easy: fail closed


async def test_a_spec_with_no_when_votes_every_task() -> None:
    run = await voted([PROPOSE] * 3, FAR, vote_spec(when=None))
    assert len(decide_requests(run)) == 3


async def test_the_calls_overlap() -> None:
    class Slow:
        active = peak = 0

        async def complete(self, request: ModelRequest) -> ModelReply:
            self.active += 1
            self.peak = max(self.peak, self.active)
            await asyncio.sleep(0.02)
            self.active -= 1
            return ModelReply(text=json.dumps(PROPOSE), model="slow")

    slow = Slow()
    deps = worker.Deps(
        FakeGate([widget_task()]), FakeTools(NEAR), slow, FakeClock(), MemorySink(), "scripted"
    )
    result = await worker.run(deps, vote_spec())
    assert result is not None and result.outcome == "proposed" and slow.peak == 3


async def test_a_ballot_that_fails_to_answer_is_the_runs_fault() -> None:
    run = await voted([PROPOSE, {"fault": "model_error"}, PROPOSE])
    assert run.result is not None and run.result.fault == "model_error"


async def test_without_the_vote_the_first_answer_decides() -> None:
    off = patterns.without(vote_spec(), "reasoning")
    run = await voted([PROPOSE, WAIT, WAIT], spec=off)
    assert run.result is not None and run.result.outcome == "proposed" and len(decide_requests(run)) == 1


def vote_file(tmp_path: Path, vote: dict[str, Any]) -> Path:
    raw = yaml.safe_load(WIDGET_SPEC.read_text())
    raw["vote"] = vote
    (tmp_path / "playbooks").mkdir(exist_ok=True)
    (tmp_path / "playbooks" / "stuck.md").write_text("play")
    path = tmp_path / "spec.yaml"
    path.write_text(yaml.safe_dump(raw))
    return path


def test_a_vote_that_could_never_pass_is_refused(tmp_path: Path) -> None:
    with pytest.raises(spec_mod.SpecError, match="more than half"):
        spec_mod.load(vote_file(tmp_path, {"n": 3, "agree": 4}))


def test_a_threshold_path_outside_the_gathered_names_is_refused(tmp_path: Path) -> None:
    when = {"path": "nothing.count", "at_least": 3}
    with pytest.raises(spec_mod.SpecError, match=r"vote\.when\.path"):
        spec_mod.load(vote_file(tmp_path, {"n": 3, "agree": 3, "when": when}))
    when = {"path": "widget.count", "at_least": 3}
    assert spec_mod.load(vote_file(tmp_path, {"n": 3, "agree": 3, "when": when})).vote is not None


def test_agree_must_be_more_than_half_of_n() -> None:
    for n, agree in [(4, 2), (3, 1), (2, 1), (3, 4)]:
        with pytest.raises(ValueError, match="more than half"):
            Vote(n=n, agree=agree)
    assert Vote(n=4, agree=3).agree == 3 and Vote(n=2, agree=2).agree == 2


async def test_two_groups_that_both_reach_agree_are_a_split_even_if_a_spec_slipped_through() -> None:
    loose = Vote.model_construct(n=4, agree=2, when=None)  # what the validator refuses
    spec = widget_spec().model_copy(update={"vote": loose})
    other = {**PROPOSE, "args": {"x": 1}}
    spec = spec.model_copy(update={"kind_args": {}})
    run = await voted([PROPOSE, other, PROPOSE, other], spec=spec)
    assert run.result is not None and run.result.fault == "split_vote"
    assert run.gate.proposals == []


async def test_a_whole_number_float_at_the_threshold_votes_and_below_it_does_not() -> None:
    at = {"get_widget": {"result": {"id": "w1", "state": "on", "count": 3.0}}}
    below = {"get_widget": {"result": {"id": "w1", "state": "on", "count": 1800.0}}}
    assert len(decide_requests(await voted([PROPOSE] * 3, at))) == 3
    spec = vote_spec(when=VoteWhen(path="widget.count", at_least=4000))
    assert len(decide_requests(await voted([PROPOSE], below, spec))) == 1
    text = {"get_widget": {"result": {"id": "w1", "state": "on", "count": "many"}}}
    assert len(decide_requests(await voted([PROPOSE] * 3, text))) == 3  # not a number: fail closed


async def test_a_faulting_call_cancels_the_rest_and_the_record_keeps_the_tokens_that_arrived() -> None:
    class Mixed:
        def __init__(self) -> None:
            self.calls = 0
            self.cancelled = 0

        async def complete(self, request: ModelRequest) -> ModelReply:
            self.calls += 1
            mine = self.calls
            if mine == 1:
                return ModelReply(text="x", model="m", input_tokens=40, output_tokens=2)
            if mine == 2:
                await asyncio.sleep(0.01)
                raise ModelError("boom")
            try:
                await asyncio.sleep(5)
            except asyncio.CancelledError:
                self.cancelled += 1
                raise
            return ModelReply(text="late", model="m")

    mixed = Mixed()
    deps = worker.Deps(
        FakeGate([widget_task()]), FakeTools(NEAR), mixed, FakeClock(), MemorySink(), "scripted"
    )
    result = await worker.run(deps, vote_spec())
    assert result is not None and result.fault == "model_error" and mixed.cancelled == 1
    record = next(r for r in deps.sink.records if r["name"] == "sample")  # type: ignore[attr-defined]
    assert record["fault"] == "model_error" and record["model"]["input_tokens"] == 40


async def test_a_vote_that_spends_the_cap_stops_the_task_at_once() -> None:
    from aag.ports.types import Budget

    spec = vote_spec().model_copy(update={"budget": Budget(task_tokens=250)})
    ballots = [{"reply": PROPOSE, "input_tokens": 100}] * 3
    run = await voted(ballots, spec=spec)
    assert run.result is not None and run.result.fault == "token_cap"
    assert run.gate.proposals == []
