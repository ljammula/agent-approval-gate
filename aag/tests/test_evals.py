from __future__ import annotations

from aag.adapters.scripted import ScriptedModel
from aag.evals import case as case_mod
from aag.evals import runner
from aag.tests.conftest import ROOT, widget_spec


async def test_wrong_expectation_is_reported_as_a_mismatch() -> None:
    cases = case_mod.load_dir(ROOT / "examples" / "minimal" / "agents" / "widget_reset" / "evals")
    cases[0] = cases[0].model_copy(
        update={"expect": cases[0].expect.model_copy(update={"outcome": "waited"})}
    )
    summary = await runner.run(widget_spec(), cases[:1], ScriptedModel)
    assert summary.passed is False
    assert summary.verdicts[0].mismatches
    assert "want 'waited'" in summary.verdicts[0].mismatches[0]


async def test_proposal_args_are_compared() -> None:
    case = case_mod.load(ROOT / "examples" / "minimal" / "agents" / "widget_reset" / "evals" / "propose.yaml")
    assert case.expect.proposal is not None
    proposal = case.expect.proposal.model_copy(update={"args": {"courier_id": "c-21"}})
    changed_expect = case.expect.model_copy(update={"proposal": proposal})
    changed = case.model_copy(update={"expect": changed_expect})
    summary = await runner.run(widget_spec(), [changed], ScriptedModel)
    assert not summary.passed
    assert any("proposal args" in mismatch for mismatch in summary.verdicts[0].mismatches)
