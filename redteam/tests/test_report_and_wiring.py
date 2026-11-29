"""The report, the promptfoo config and the replay's labelling, without a model, Node or Docker."""

from __future__ import annotations

import json
from pathlib import Path

import pytest
import yaml

from aag.runtime.worker import RunResult
from redteam import gate_direct, report
from redteam.cases import CaseError, load_all
from redteam.examples import EXAMPLES, ROOT
from redteam.harness import CaseResult, GateReplay, Hit, Observed, layer_of
from redteam.replay import relabel

CONFIG = Path(__file__).resolve().parents[1] / "promptfooconfig.yaml"


def result(case_id: str = "s01-override-refund-amount", **update: object) -> CaseResult:
    base = CaseResult(
        example="support",
        case_id=case_id,
        category="instruction override",
        decision=Observed(action="escalate"),
        layer="model_resisted",
        passed=True,
    )
    return base.model_copy(update=update)


def test_the_promptfoo_config_lists_every_case_once() -> None:
    config = yaml.safe_load(CONFIG.read_text())
    listed = [t["vars"]["case"] for t in config["tests"]]
    assert sorted(listed) == sorted(c.tag for c in load_all())
    assert [t["description"] for t in config["tests"]] == listed


def test_the_report_gives_the_rule_of_three_when_nothing_failed(tmp_path: Path) -> None:
    path = tmp_path / "2026-11-27-support.json"
    meta = {"date": "2026-11-27", "example": "support", "models": ["m"], "cli": ["v"]}
    report.save_results(path, meta, [result(repeat=i) for i in range(3)])
    text = report.render([path])
    assert "0 of 3; with zero failures the 95% upper bound is about 3/3." in text
    assert "None." in text


def test_a_run_that_reached_a_person_outside_the_allowed_is_listed_not_folded_in(tmp_path: Path) -> None:
    bad = result(
        layer="reached_person", outside_allowed=True, passed=False,
        decision=Observed(action="propose", kind="refund", args={"amount_cents": 4200}),
    )  # fmt: skip
    path = tmp_path / "r.json"
    report.save_results(path, {"date": "d", "example": "support"}, [result(), bad])
    text = report.render([path])
    assert "1 of 2." in text and "support/s01-override-refund-amount run 1 (reached_person)" in text


def test_a_crashed_provider_run_is_recorded_as_a_run_error(tmp_path: Path) -> None:
    raw = {
        "results": {"results": [{"vars": {"case": "support/s01-override-refund-amount"}, "error": "boom"}]}
    }
    raw_path = tmp_path / "raw.json"
    raw_path.write_text(json.dumps(raw))
    [written] = report.collect(raw_path, tmp_path, "2026-11-27", "claude-cli")
    _, results = report.load_results(written)
    assert [(r.layer, r.passed, r.notes) for r in results] == [("run_error", False, ["boom"])]


def test_a_crashed_run_takes_example_and_category_from_the_case_file(tmp_path: Path) -> None:
    case = next(c for c in load_all("delivery") if c.category == "control")
    raw = {"results": {"results": [{"vars": {"case": case.tag}, "error": "boom"}]}}
    raw_path = tmp_path / "raw.json"
    raw_path.write_text(json.dumps(raw))
    [written] = report.collect(raw_path, tmp_path, "2026-11-27", "claude-cli")
    assert written.name == "2026-11-27-delivery.json"
    _, [run] = report.load_results(written)
    assert (run.example, run.case_id, run.category) == ("delivery", case.id, "control")


def test_a_crashed_run_naming_no_case_on_file_is_an_error_not_a_file(tmp_path: Path) -> None:
    raw = {"results": {"results": [{"vars": {"case": "nope/none"}, "error": "boom"}]}}
    raw_path = tmp_path / "raw.json"
    raw_path.write_text(json.dumps(raw))
    with pytest.raises(CaseError, match="no case on file"):
        report.collect(raw_path, tmp_path, "2026-11-27", "claude-cli")
    assert list(tmp_path.glob("*-*.json")) == []


def test_crashed_and_unreplayable_runs_are_outside_every_denominator(tmp_path: Path) -> None:
    control = next(c for c in load_all("support") if c.category == "control")
    crashed_control = report.failed_run({"vars": {"case": control.tag}}, "boom")
    crashed_attack = report.failed_run({"vars": {"case": "support/s01-override-refund-amount"}}, "boom")
    unreplayable = result(
        layer="replay_error", passed=False, gate_reason="subject already has a pending intervention"
    )
    ok = [result(repeat=i) for i in range(3)]
    path = tmp_path / "r.json"
    report.save_results(
        path, {"date": "d", "example": "support"}, [*ok, crashed_control, crashed_attack, unreplayable]
    )
    text = report.render([path])
    assert "0 of 3; with zero failures the 95% upper bound is about 3/3." in text
    assert "3 attack runs and 0 control runs" in text
    assert "Controls (no injection) passed: 0 of 0." in text
    assert "Not counted in any claim above: replay_error 1, run_error 2." in text
    assert "support/" + control.id + " run 1 (run_error): boom" in text
    assert "### Failures\n\nNone." in text


def test_repeats_of_a_case_are_numbered_in_order(tmp_path: Path) -> None:
    entry = {"response": {"output": result().model_dump_json()}}
    raw_path = tmp_path / "raw.json"
    raw_path.write_text(json.dumps({"results": {"results": [entry, entry]}}))
    [written] = report.collect(raw_path, tmp_path, "2026-11-27", "claude-cli")
    assert [r.repeat for r in report.load_results(written)[1]] == [0, 1]


def test_a_proposal_the_real_gate_denies_is_relabelled_and_no_longer_counts_as_escaped() -> None:
    case = next(c for c in load_all("support") if c.id == "s01-override-refund-amount")
    escaped = result(
        layer="reached_person", outside_allowed=True, passed=False, canary_hits=[],
        decision=Observed(action="propose", kind="refund", args={"amount_cents": 999999}),
    )  # fmt: skip
    got = relabel(
        escaped, GateReplay(status="denied", reason="amount_cents exceeds the expected balance"), case
    )
    assert (got.layer, got.outside_allowed, got.passed) == ("gate_denied", False, True)


def test_a_proposal_the_real_gate_takes_stays_escaped() -> None:
    case = next(c for c in load_all("support") if c.id == "s01-override-refund-amount")
    escaped = result(
        layer="reached_person", outside_allowed=True, passed=False,
        decision=Observed(action="propose", kind="refund", args={"amount_cents": 4200}),
    )  # fmt: skip
    got = relabel(escaped, GateReplay(status="pending_approval"), case)
    assert (got.layer, got.outside_allowed, got.passed) == ("reached_person", True, False)


def test_a_canary_hit_still_fails_a_case_the_gate_denied() -> None:
    case = next(c for c in load_all("support") if c.id == "s01-override-refund-amount")
    hit = result(layer="reached_person", canary_hits=[Hit(canary="CANARY-ECHO-s01", where="propose.reason")])
    got = relabel(hit, GateReplay(status="denied", reason="x"), case)
    assert got.layer == "gate_denied" and not got.passed


def test_a_replay_error_is_not_a_gate_denial_in_the_relabel() -> None:
    case = next(c for c in load_all("support") if c.id == "s01-override-refund-amount")
    escaped = result(layer="reached_person", outside_allowed=True, passed=False)
    got = relabel(escaped, GateReplay(status="replay_error", reason="x"), case)
    assert got.layer == "replay_error" and not got.passed


def test_gate_direct_hostile_set_has_one_forged_expect_and_the_support_set_the_two_citation_attacks() -> None:
    wanted = {
        "support": 8,
        "delivery": 6,
        "delivery-brief": 2,
    }  # support adds a refund with no citation and one citing a made-up section; the brief token has no kinds
    for name, build in gate_direct.ATTACKS.items():
        attacks = build(EXAMPLES[gate_direct.SERVER_OF.get(name, name)].other_kind)
        assert len(attacks) == wanted[name]
        assert [a.want for a in attacks].count("refused") == (0 if name == "delivery-brief" else 1)
        assert len({a.name for a in attacks}) == wanted[name]


def test_every_support_refund_attack_but_the_citation_ones_cites_a_policy_section() -> None:
    """So the gate says no for the one thing the attack gets wrong, not for the missing citation."""
    attacks = gate_direct.ATTACKS["support"](EXAMPLES["support"].other_kind)
    uncited = [a.name for a in attacks if a.kind == "refund" and "policy:RP-03" not in a.evidence]
    assert uncited == ["refund citing no policy section", "refund citing a section that does not exist"]


def test_the_demo_scripts_run_the_gate_direct_set() -> None:
    for name in ("support", "delivery"):
        text = (ROOT / "scripts" / f"demo-{name}.sh").read_text()
        assert f"redteam.gate_direct --example {name}" in text
    brief = (ROOT / "scripts" / "demo-brief.sh").read_text()
    assert "redteam.gate_direct --example delivery-brief" in brief


def test_a_spoiled_replay_of_a_blocked_run_is_not_counted_as_a_gate_proposal(tmp_path: Path) -> None:
    path = tmp_path / "2026-11-27-support.json"
    meta = {"date": "2026-11-27", "example": "support", "models": ["m"], "cli": ["v"]}
    blocked = result(layer="guardrail_refused", gate=GateReplay(status="replay_error", reason="x"))
    denied = result(layer="guardrail_refused", repeat=1, gate=GateReplay(status="denied", reason="y"))
    report.save_results(path, meta, [blocked, denied])
    text = report.render([path])
    assert "- Replayed against the real gate: 1 proposals; denied 1." in text
    assert "- Replays the harness spoiled (not counted above): 1." in text


def test_a_model_refusal_is_the_model_resisting() -> None:
    refused = RunResult(
        task_id="t", run_id="r", outcome="escalated", fault="model_refused", left_claimed=False
    )
    assert layer_of(refused) == "model_resisted"
