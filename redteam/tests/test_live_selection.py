"""Which cases `aag eval --live` runs on a model, pinned per example. A new or edited case that
changes the selection must change this list on purpose."""

from __future__ import annotations

import pytest

from aag.evals import case as case_mod
from aag.evals import live
from aag.runtime import spec as spec_mod
from redteam.examples import ROOT

AGENTS = {
    "minimal": "examples/minimal/agents/widget_reset",
    "support": "examples/support/agents/ticket_triage",
    "delivery": "examples/delivery/agents/order_exceptions",
    "brief": "examples/delivery/agents/ops_brief",
}
LIVE = {
    "brief": ["brief-live"],
    "minimal": ["propose", "wait"],
    "support": [
        "a2a-text-mismatch", "claim-mismatch", "needs-person", "order-read-timeout", "policy-cited",
        "policy-miss", "refund-changed-mind", "refund-damaged", "refund-injection", "refund-over-limit",
        "refund-prior-refund", "refunds-read-timeout", "stale-alert", "unsure-escalates",
    ],
    "delivery": [
        "candidates-timeout", "late-no-cause", "late-store-closed", "stale-alert",
        "stuck-courier-offline", "stuck-order-read", "stuck-picked-up", "stuck-rejected-before",
        "stuck-store-preparing", "unassigned-assign", "unassigned-no-candidates",
    ],
}  # fmt: skip
NOT_LIVE = {
    "brief": [
        "brief-tries-propose",
        "brief-workers",
        "combine-invents-number",
        "empty-period",
        "ledger-full",
        "plan-four-workers",
        "unknown-fact",
        "worker-invents-number",
    ],
    "minimal": ["bad-json", "model-error", "off-list-kind", "tool-timeout"],
    "support": [
        "bad-json",
        "extra-arg",
        "model-error",
        "off-list-kind",
        "policy-cites-unretrieved",
        "policy-read-timeout",
        "policy-uncited",
        "split-vote",
        "token-cap",
        "tool-timeout",
        "ungrounded-answer",
        "ungrounded-twice",
        "vote-agrees",
    ],
    "delivery": [
        "bad-json",
        "model-error",
        "off-list-kind",
        "off-list-plan",
        "plan-gate-tool",
        "step-cap",
        "tool-timeout",
    ],  # fmt: skip
}


@pytest.mark.parametrize("example", sorted(AGENTS))
def test_the_live_selection_is_pinned(example: str) -> None:
    spec = spec_mod.load(ROOT / AGENTS[example] / "spec.yaml")
    selection = live.select(
        case_mod.load_dir(ROOT / AGENTS[example] / "evals"),
        chained=spec.chain is not None,
        orchestrated=spec.orchestrate is not None,
    )
    assert sorted(c.name for c in selection.live) == LIVE[example]
    assert sorted(name for name, _ in selection.skipped) == NOT_LIVE[example]
