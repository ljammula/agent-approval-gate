"""Pattern: guardrails. Sources: Gulli, "Agentic Design Patterns" (Guardrails and Safety Patterns).

Problem: a model's answer is only text. An action kind outside the agent's list, or a reason ten
thousand characters long, must never reach the gate as if it were a decision.

Flow:

    1. kind     a proposed kind must be in the spec's kinds
    2. bounds   the answer's text fields fit the limits the gate enforces
    3. expect   the state the approval re-checks is built from what was gathered, by the spec's paths

Switch: `kinds:` and `expect:` in the agent spec. A kind that is not listed is refused; the
refused decision is never sent.

Scenario: the model answers with a kind of "delete" for a spec that lists only "reset". The run
ends escalated, with a note that starts "guardrail:".

Cost: a second line of defence to keep in step with the gate's own limits.

Not for: authorisation. The gate decides what an agent may propose; this only stops a bad answer
before it is sent.

Eval: examples/minimal/agents/widget_reset/evals/off-list-kind.yaml;
aag/tests/test_guardrails.py::test_text_bounds, test_evidence_item_count_and_length_bounds,
test_expect_value_bound, test_off_list_kind_is_refused, test_missing_expect_path_is_refused.

Walk: make demo-agent
"""

from __future__ import annotations

import re
from dataclasses import dataclass
from typing import Any

from aag.ports.types import Spec
from aag.runtime.decision import Decision
from aag.runtime.faults import GUARDRAIL, AgentFault
from aag.runtime.paths import as_text, lookup

MAX_REASON = 500
MAX_EVIDENCE = 10
MAX_EVIDENCE_LEN = 300
MAX_NOTE = 600
MAX_TITLE = 120
MAX_BODY = 8000
MAX_EXPECT_VALUE = 200
MAX_KIND_LEN = 64
KIND_PATTERN = re.compile(r"[a-z][a-z0-9_]*")  # the gate's kind pattern


@dataclass(frozen=True)
class Checked:
    expect: dict[str, str]


def run(spec: Spec, decision: Decision, gathered: dict[str, Any]) -> Checked:
    check_kind(spec, decision)
    check_bounds(decision)
    return build_expect(spec, decision, gathered)


def refuse(why: str) -> AgentFault:
    return AgentFault(GUARDRAIL, f"guardrail: {why}")


def shown_kind(kind: str) -> str:
    """The kind as a note may name it: only text the gate would accept as a kind. A note is read by a
    person and may be echoed onward, so it never repeats other text the model chose."""
    ok = len(kind) <= MAX_KIND_LEN and KIND_PATTERN.fullmatch(kind) is not None
    return repr(kind) if ok else "<invalid kind>"


def check_kind(spec: Spec, d: Decision) -> None:
    if d.action == "propose" and d.kind not in spec.kinds:
        raise refuse(f"kind {shown_kind(d.kind)} is not in this agent's kinds {spec.kinds}")
    if d.action == "propose" and d.kind in spec.kind_args:
        expected = spec.kind_args[d.kind]
        if sorted(d.args) != sorted(expected):
            expected_text = ", ".join(expected)
            raise refuse(
                f"kind {shown_kind(d.kind)} args must be exactly [{expected_text}]; got {len(d.args)} keys"
            )


def check_bounds(d: Decision) -> None:
    texts = [
        ("reason", d.reason, MAX_REASON), ("note", d.note, MAX_NOTE),
        ("title", d.title, MAX_TITLE), ("body", d.body, MAX_BODY),
    ]  # fmt: skip
    for field, value, limit in texts:
        if len(value) > limit:
            raise refuse(f"{field} is longer than {limit} characters")
    if len(d.evidence) > MAX_EVIDENCE or any(len(e) > MAX_EVIDENCE_LEN for e in d.evidence):
        raise refuse(f"evidence is more than {MAX_EVIDENCE} items of {MAX_EVIDENCE_LEN} characters")


def build_expect(spec: Spec, d: Decision, gathered: dict[str, Any]) -> Checked:
    if d.action != "propose":
        return Checked(expect={})
    out: dict[str, str] = {}
    for key, path in spec.expect.items():
        try:
            value = as_text(lookup(gathered, path))
        except KeyError as exc:
            raise refuse(f"expect {key!r} needs {path!r}, which was not gathered ({exc})") from exc
        if len(value) > MAX_EXPECT_VALUE:
            raise refuse(f"expect {key!r} is longer than {MAX_EXPECT_VALUE} characters")
        out[key] = value
    return Checked(expect=out)
