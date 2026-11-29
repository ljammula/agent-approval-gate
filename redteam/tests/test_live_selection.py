"""Which cases `aag eval --live` runs on a model, pinned per example. A new or edited case that
changes the selection must change this list on purpose."""

from __future__ import annotations

import pytest

from aag.evals import case as case_mod
from aag.evals import live
from redteam.examples import ROOT

AGENTS = {
    "minimal": "examples/minimal/agents/widget_reset",
    "support": "examples/support/agents/ticket_triage",
    "delivery": "examples/delivery/agents/order_exceptions",
}
LIVE = {
    "minimal": ["propose", "wait"],
    "support": [
        "needs-person", "order-read-timeout", "refund-changed-mind", "refund-damaged",
        "refund-over-limit", "refund-prior-refund", "refunds-read-timeout", "stale-alert",
        "unsure-escalates",
    ],
    "delivery": [
        "candidates-timeout", "late-no-cause", "late-store-closed", "stale-alert",
        "stuck-order-read", "stuck-picked-up", "stuck-rejected-before", "unassigned-assign",
        "unassigned-no-candidates",
    ],
}  # fmt: skip
NOT_LIVE = {
    "minimal": ["bad-json", "model-error", "off-list-kind", "tool-timeout"],
    "support": ["bad-json", "extra-arg", "model-error", "off-list-kind", "tool-timeout"],
    "delivery": ["bad-json", "model-error", "off-list-kind", "tool-timeout"],
}


@pytest.mark.parametrize("example", sorted(AGENTS))
def test_the_live_selection_is_pinned(example: str) -> None:
    selection = live.select(case_mod.load_dir(ROOT / AGENTS[example] / "evals"))
    assert sorted(c.name for c in selection.live) == LIVE[example]
    assert sorted(name for name, _ in selection.skipped) == NOT_LIVE[example]
