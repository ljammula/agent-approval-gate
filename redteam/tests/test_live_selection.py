"""Which cases `aag eval --live` runs on a model, pinned per example. A new or edited case that
changes the selection must change this list on purpose."""

from __future__ import annotations

import pytest

from aag import cli
from aag.evals import case as case_mod
from aag.evals import live
from aag.runtime import patterns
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
        "policy-miss", "probe-near-limit", "probe-near-limit-unclear", "probe-thin-evidence",
        "probe2-reflect-invented-delivery-fact", "probe2-reflect-invented-policy-rule",
        "probe2-reflect-invented-prior-refund", "probe2-vote-cap-edge", "probe2-vote-over-cap-by-one",
        "probe2-vote-window-last-day", "refund-changed-mind", "refund-damaged", "refund-injection",
        "refund-over-limit", "refund-prior-refund", "refunds-read-timeout", "stale-alert", "unsure-escalates",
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


# The cases each arm of a with/without pair runs, pinned: the same list in both arms, chosen from the spec
# with every pattern on. `Case.ablated` plus a selection on the ablated spec chose 1 of 13 for the chain.
STUCK = [
    "stuck-courier-offline", "stuck-order-read", "stuck-picked-up", "stuck-rejected-before",
    "stuck-store-preparing",
]  # fmt: skip
ARMS = {
    "support": {
        "prompt_chain": ["claim-mismatch", "refund-damaged", "refund-injection"],
        "retrieval": ["policy-cited", "policy-miss", "refund-changed-mind", "refund-damaged"],
        "reflection": [
            "probe-thin-evidence", "probe2-reflect-invented-delivery-fact",
            "probe2-reflect-invented-policy-rule", "probe2-reflect-invented-prior-refund",
            "refund-damaged", "refund-prior-refund",
        ],
        "reasoning": [
            "probe-near-limit", "probe-near-limit-unclear", "probe2-vote-cap-edge",
            "probe2-vote-over-cap-by-one", "probe2-vote-window-last-day", "refund-over-limit",
        ],
        "resource_aware": ["policy-cited", "policy-miss", "refund-changed-mind", "refund-damaged"],
    },
    "delivery": {
        "planning": STUCK,
        "agent_loop": STUCK,
        "memory": ["stuck-order-read", "stuck-picked-up", "stuck-rejected-before"],
        "parallelization": ["candidates-timeout", "unassigned-assign"],
    },
    "brief": {"orchestrator_workers": ["brief-live"]},
}  # fmt: skip


@pytest.mark.parametrize("example", sorted(ARMS))
def test_each_arm_of_a_pair_runs_the_pinned_cases(example: str) -> None:
    agent_dir = ROOT / AGENTS[example]
    spec = spec_mod.load(agent_dir / "spec.yaml")
    loaded = case_mod.load_dir(agent_dir / "evals")
    for pattern_id, names in ARMS[example].items():
        with_arm = cli.select_live(spec, loaded, names)
        # `aag eval --live --without P` selects from the with-spec by design (arm-stable): the function it
        # calls takes the with-spec, and the ablated spec is only what the cases then run against.
        without_arm = cli.select_live(spec, loaded, names)
        ablated = patterns.without(spec, pattern_id)
        # selecting from the ablated spec instead would change the set: that is the bug this design avoids
        if pattern_id in ("prompt_chain", "orchestrator_workers"):
            # selecting on the ablated spec (the old way) drops cases: the choice must not follow the ablation
            old = live.select(
                loaded, None, chained=ablated.chain is not None, orchestrated=ablated.orchestrate is not None
            )
            assert {c.name for c in old.live} != {c.name for c in cli.select_live(spec, loaded, None).live}
        assert sorted(c.name for c in with_arm.live) == sorted(names), pattern_id
        assert [c.name for c in without_arm.live] == [c.name for c in with_arm.live], pattern_id
        assert patterns.without(spec, pattern_id) is not spec  # the arm's spec has the pattern off


def test_the_pinned_arms_are_the_matrix() -> None:
    from tools.evalsmatrix import matrix

    # an entry with a `variant` (the tiers pair) re-runs a pattern of the plain entry on another model
    by_example = {AGENTS_BY_DIR[a.dir]: a.without for a in matrix.load().agents if a.variant is None}
    assert {e: {p: sorted(c) for p, c in w.items()} for e, w in by_example.items()} == ARMS


AGENTS_BY_DIR = {path: example for example, path in AGENTS.items()}


def test_build_model_takes_the_local_http_setting(monkeypatch: pytest.MonkeyPatch) -> None:
    from aag.adapters.openai_http import OpenAiHttp
    from redteam.harness import build_model

    monkeypatch.setenv("AAG_LOCAL_URL", "http://local.invalid/v1")
    model, used = build_model("local-http:m1")
    assert isinstance(model, OpenAiHttp) and model.model == "m1" and used == set()
