from __future__ import annotations

from typing import Any

from aag.adapters.scripted import ScriptedModel
from aag.evals import case as case_mod
from aag.evals import runner
from aag.ports.types import Spec
from aag.runtime import patterns
from aag.tests.conftest import ROOT, widget_spec

WIDGET_CASES = ROOT / "examples" / "minimal" / "agents" / "widget_reset" / "evals"

REJECTED_BEFORE: dict[str, Any] = {
    "name": "rejected-before",
    "task": {"kind": "stuck", "subject": {"kind": "widget", "id": "w1"}, "payload": {"state": "on"}},
    "tools": {
        "get_widget": {"result": {"id": "w1", "state": "on"}},
        "list_interventions": {
            "result": {
                "interventions": [
                    {
                        "kind": "reset",
                        "status": "rejected",
                        "created_at": "2026-11-20T09:00:00Z",
                        "decided_at": "2026-11-20T09:05:00Z",
                    }
                ]
            }
        },
    },
    "model": [{"action": "escalate", "note": "reset was rejected before"}],
    "expect": {
        "outcome": "escalated",
        "proposals": 0,
        "prompt_contains": ["reset rejected 2026-11-20T09:05:00Z"],
    },
    "without": {
        "memory": {
            "model": [{"action": "propose", "kind": "reset", "reason": "stuck", "evidence": ["read"]}],
            "expect": {"outcome": "proposed", "proposals": 1, "prompt_lacks": ["Earlier proposals"]},
        }
    },
}


def remembering_spec() -> Spec:
    return widget_spec().model_copy(update={"memory": "ledger"})


async def test_wrong_expectation_is_reported_as_a_mismatch() -> None:
    cases = case_mod.load_dir(WIDGET_CASES)
    cases[0] = cases[0].model_copy(
        update={"expect": cases[0].expect.model_copy(update={"outcome": "waited"})}
    )
    summary = await runner.run(widget_spec(), cases[:1], ScriptedModel)
    assert summary.passed is False
    assert summary.verdicts[0].mismatches
    assert "want 'waited'" in summary.verdicts[0].mismatches[0]


async def test_proposal_args_are_compared() -> None:
    case = case_mod.load(WIDGET_CASES / "propose.yaml")
    assert case.expect.proposal is not None
    proposal = case.expect.proposal.model_copy(update={"args": {"courier_id": "c-21"}})
    changed_expect = case.expect.model_copy(update={"proposal": proposal})
    changed = case.model_copy(update={"expect": changed_expect})
    summary = await runner.run(widget_spec(), [changed], ScriptedModel)
    assert not summary.passed
    assert any("proposal args" in mismatch for mismatch in summary.verdicts[0].mismatches)


async def test_proposal_evidence_contains_compares_whole_lines() -> None:
    case = case_mod.load(WIDGET_CASES / "propose.yaml")
    assert case.expect.proposal is not None
    lines = ["get_widget returned state on", "get_widget returned"]  # the second is only part of a line
    proposal = case.expect.proposal.model_copy(update={"evidence_contains": lines})
    changed = case.model_copy(update={"expect": case.expect.model_copy(update={"proposal": proposal})})
    summary = await runner.run(widget_spec(), [changed], ScriptedModel)
    assert summary.verdicts[0].mismatches == ["proposal evidence lacks 'get_widget returned'"]


async def test_without_uses_the_case_override() -> None:
    spec, case = remembering_spec(), case_mod.Case.model_validate(REJECTED_BEFORE)
    on = await runner.run(spec, [case], ScriptedModel)
    assert on.passed, on.lines

    off_spec = patterns.without(spec, "memory")
    off = await runner.run(off_spec, [case.ablated("memory")], ScriptedModel)
    assert off.passed, off.lines  # the override scripts a proposal and expects it

    # the same spec with the unchanged case does not meet the case's expectation
    unchanged = await runner.run(off_spec, [case], ScriptedModel)
    assert not unchanged.passed
    assert any("the model request lacks" in m for m in unchanged.verdicts[0].mismatches)


async def test_a_case_without_the_key_passes_unchanged() -> None:
    case = case_mod.load(WIDGET_CASES / "propose.yaml")
    assert case.ablated("memory") is case


async def test_prompt_contains_and_lacks_read_the_whole_model_request() -> None:
    case = case_mod.load(WIDGET_CASES / "propose.yaml")
    wanted = case.expect.model_copy(
        update={"prompt_contains": ["Playbook:"], "prompt_lacks": ["The widget as"]}
    )
    summary = await runner.run(widget_spec(), [case.model_copy(update={"expect": wanted})], ScriptedModel)
    assert summary.verdicts[0].mismatches == ["the model request contains 'The widget as'"]


async def test_prompts_are_checked_per_step() -> None:
    chained = {
        **REJECTED_BEFORE,
        "model": [{"action": "escalate", "note": "x"}],
        "expect": {
            "outcome": "escalated",
            "prompts": {"decide": {"contains": ["Playbook:"], "lacks": ["Earlier proposals"]}},
        },
    }
    case = case_mod.Case.model_validate(chained)
    summary = await runner.run(widget_spec(), [case], ScriptedModel)
    assert summary.passed, summary.lines

    wrong = {"decide": {"contains": ["nowhere"], "lacks": ["Playbook:"]}, "extract": {"contains": ["x"]}}
    bad = case_mod.Case.model_validate({**chained, "expect": {"outcome": "escalated", "prompts": wrong}})
    mismatches = (await runner.run(widget_spec(), [bad], ScriptedModel)).verdicts[0].mismatches
    assert mismatches == [
        "the decide request lacks 'nowhere'",
        "the decide request contains 'Playbook:'",
        "no extract request was made",
    ]


async def test_a_prompts_expectation_for_a_step_that_never_ran_is_a_mismatch() -> None:
    expect = {"outcome": "escalated", "prompts": {"extract": {"lacks": ["anything"]}}}
    case = case_mod.Case.model_validate(
        {**REJECTED_BEFORE, "model": [{"action": "escalate", "note": "x"}], "expect": expect}
    )
    mismatches = (await runner.run(widget_spec(), [case], ScriptedModel)).verdicts[0].mismatches
    assert mismatches == ["no extract request was made"]
