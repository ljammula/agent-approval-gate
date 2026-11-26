from __future__ import annotations

from agents.adapters.scripted import ScriptedModel
from agents.evals import case as case_mod
from agents.evals import runner
from agents.tests.conftest import ROOT, widget_spec


async def test_wrong_expectation_is_reported_as_a_mismatch() -> None:
    cases = case_mod.load_dir(ROOT / "cmd" / "aag-dev" / "agent" / "evals")
    cases[0] = cases[0].model_copy(
        update={"expect": cases[0].expect.model_copy(update={"outcome": "waited"})}
    )
    summary = await runner.run(widget_spec(), cases[:1], ScriptedModel)
    assert summary.passed is False
    assert summary.verdicts[0].mismatches
    assert "want 'waited'" in summary.verdicts[0].mismatches[0]
