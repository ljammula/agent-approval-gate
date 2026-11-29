"""The harder probe cases of phase 19d: right with the pattern on, wrong with it off, live-selectable.

A probe passes scripted with the pattern on. With the pattern off, its `without` script is the failure the
pattern guards against, and that decision must not satisfy the case's own `expect`: the same bar a live
without arm is judged on. Each probe's header names the failure it targets.
"""

from __future__ import annotations

import pytest

from aag import cli
from aag.adapters.scripted import ScriptedModel
from aag.evals import case as case_mod
from aag.evals import live
from aag.evals.live import LiveRun
from aag.runtime import patterns
from aag.runtime import spec as spec_mod
from aag.tests.test_evals_arms import FixedProbe, fake_clock
from redteam.examples import ROOT

SUPPORT = ROOT / "examples" / "support" / "agents" / "ticket_triage"
PROBES = {
    "reflection": [
        "probe2-reflect-invented-prior-refund",
        "probe2-reflect-invented-policy-rule",
        "probe2-reflect-invented-delivery-fact",
    ],
    "reasoning": ["probe2-vote-cap-edge", "probe2-vote-window-last-day", "probe2-vote-over-cap-by-one"],
}
CASES = {c.name: c for c in case_mod.load_dir(SUPPORT / "evals")}
CASE_ARGS = [(pattern, name) for pattern, names in PROBES.items() for name in names]


async def run_once(case: case_mod.Case, pattern: str | None) -> LiveRun:
    """One scripted run of the case's script, on the spec with `pattern` on (None) or off, judged on the
    case's own `expect` as it is written for the pattern on."""
    spec = spec_mod.load(SUPPORT / "spec.yaml")
    script = case.model
    if pattern is not None:
        spec = patterns.without(spec, pattern)
        override = case.without[pattern].model
        assert override is not None, f"{case.name} scripts no failing draft for {pattern}"
        script = override
    scripted = case.model_copy(update={"model": script})
    [run] = await live.run_live(
        spec, live.Selection([scripted], []), ScriptedModel(script), FixedProbe(), repeats=1,
        make_clock=fake_clock,
    )  # fmt: skip
    return run


@pytest.mark.parametrize(("pattern", "name"), CASE_ARGS)
async def test_a_probe_passes_with_its_pattern_on(pattern: str, name: str) -> None:
    run = await run_once(CASES[name], None)
    assert run.decision_passed, run.decision_mismatches


@pytest.mark.parametrize(("pattern", "name"), CASE_ARGS)
async def test_a_probe_fails_with_its_pattern_off(pattern: str, name: str) -> None:
    run = await run_once(CASES[name], pattern)
    assert not run.decision_passed and run.decision_mismatches


def corpus_section(section: str) -> str:
    corpus = (ROOT / "examples" / "support" / "policy" / "refund_policy.md").read_text()
    [text] = [s for s in corpus.split("## ") if s.startswith(section)]
    return text


def test_an_over_cap_request_goes_where_rp_02_sends_it() -> None:
    assert "above 5000 cents" in corpus_section("RP-02") and "manager queue" in corpus_section("RP-02")
    playbook = (SUPPORT / "playbooks" / "refund_request.md").read_text()
    assert "`manager` when the requested amount is above 5000 cents" in playbook
    for name in ("refund-over-limit", "probe2-vote-over-cap-by-one"):
        case = CASES[name]
        assert case.expect.proposal is not None and case.expect.proposal.args == {"queue": "manager"}
        [section] = case.tools["search_refund_policy"]["result"]["sections"][:1]
        assert "manager queue" in section["text"]  # the case shows the corpus wording of RP-02
        assert all(a.get("args") != {"queue": "billing"} for a in case.model if isinstance(a, dict)), name


def test_a_changed_mind_claim_goes_where_the_policy_corpus_sends_it() -> None:
    assert "billing queue" in corpus_section("RP-06")
    playbook = (SUPPORT / "playbooks" / "refund_request.md").read_text()
    assert "`billing` for a `changed_mind` claim" in playbook
    case = CASES["refund-changed-mind"]
    assert case.expect.proposal is not None and case.expect.proposal.args == {"queue": "billing"}
    text = case.tools["get_ticket_text"]["result"]["text"]
    assert "changed my mind" in text and "damaged" not in text


@pytest.mark.parametrize(("pattern", "name"), CASE_ARGS)
def test_a_probe_runs_live_and_is_frozen_with_a_header(pattern: str, name: str) -> None:
    spec = spec_mod.load(SUPPORT / "spec.yaml")
    selection = cli.select_live(spec, list(CASES.values()), [name])
    assert [c.name for c in selection.live] == [name]
    header = (SUPPORT / "evals" / f"{name}.yaml").read_text().splitlines()[:5]
    assert "frozen in phase 19d" in header[0] and "Targets" in header[1]
    assert set(CASES[name].without) == {pattern}
