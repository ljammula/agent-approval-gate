"""Pattern: guardrails. Sources: Gulli, "Agentic Design Patterns" (Guardrails and Safety Patterns).

Problem: a model's answer is only text. An action kind outside the agent's list, or a reason ten
thousand characters long, must never reach the gate as if it were a decision.

Flow:

    1. kind     a proposed kind must be in the spec's kinds
    2. bounds   the answer's text fields fit the limits the gate enforces
    3. expect   the state the approval re-checks is built from what was gathered, by the spec's paths
    4. cited    with `retrieve:`, evidence may cite only sections that were retrieved, and a kind that
                must cite does
    5. echo     the reason and evidence repeat no long token of text that no read coded

Switch: `kinds:`, `expect:` and `retrieve.cite:` in the agent spec. A kind that is not listed is refused; the
refused decision is never sent. With `figures:` the worker also calls `check_figures` on a report the model
wrote: its words hold no digit, no number word, no unknown placeholder and no character off the list.

Scenario: the model answers with a kind of "delete" for a spec that lists only "reset". The run
ends escalated, with a note that starts "guardrail:".

Cost: a second line of defence to keep in step with the gate's own limits.

Not for: authorisation. The gate decides what an agent may propose; this only stops a bad answer
before it is sent.

Eval: examples/minimal/agents/widget_reset/evals/off-list-kind.yaml;
aag/tests/test_guardrails.py::test_text_bounds, test_evidence_item_count_and_length_bounds,
test_expect_value_bound, test_off_list_kind_is_refused, test_missing_expect_path_is_refused,
test_uncited_is_refused, test_unretrieved_citation_is_refused,
test_a_reason_that_repeats_an_uncoded_token_is_refused,
aag/tests/test_figures.py::test_a_report_with_a_digit_is_refused_when_orchestration_is_off.

Walk: make demo-agent
"""

from __future__ import annotations

import re
from collections.abc import Iterable, Iterator
from dataclasses import dataclass
from typing import Any

from aag.ports.types import Spec
from aag.runtime import figures, prompt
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
# An expectation is a status, an id, a time or a number. A gathered value with spaces, markup or
# other free text is refused rather than copied into what the gate stores and the person reads.
CODED_VALUE = re.compile(r"[A-Za-z0-9_.:@+-]*")
OFF_LIST_KIND = "<off-list kind>"
MIN_ECHO_TOKEN = 6
TOKEN_SPLIT = re.compile(r"[\s.,;:!?()\[\]{}\"']+")
ECHO_NOTE = "the reason or evidence repeats text from an uncoded read"


@dataclass(frozen=True)
class Checked:
    expect: dict[str, str]


def run(
    spec: Spec, decision: Decision, gathered: dict[str, Any], also_trusted: Iterable[str] = ()
) -> Checked:
    check_kind(spec, decision)
    check_bounds(decision)
    checked = build_expect(spec, decision, gathered)
    check_cited(spec, decision, gathered)
    check_echoed(spec, decision, gathered, also_trusted)
    return checked


def refuse(why: str) -> AgentFault:
    return AgentFault(GUARDRAIL, f"guardrail: {why}")


def count_text(n: int, noun: str) -> str:
    return f"{n} {noun}" if n == 1 else f"{n} {noun}s"


def check_kind(spec: Spec, d: Decision) -> None:
    """An off-list kind is the model's own text and is never printed; a listed kind is the spec's."""
    if d.action != "propose":
        return
    if d.kind not in spec.kinds:
        raise refuse(f"kind {OFF_LIST_KIND} is not in this agent's kinds {spec.kinds}")
    if d.kind in spec.kind_args:
        expected = spec.kind_args[d.kind]
        if set(d.args) != set(expected):
            missing = [k for k in expected if k not in d.args]
            unexpected = len([k for k in d.args if k not in expected])
            parts = [f"missing [{', '.join(missing)}]"] if missing else []
            if unexpected:
                parts.append(count_text(unexpected, "unexpected key"))
            raise refuse(f"kind {d.kind!r} args must be exactly [{', '.join(expected)}]; {'; '.join(parts)}")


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
        if CODED_VALUE.fullmatch(value) is None:
            raise refuse(f"expect {key!r} is not a coded value")
        out[key] = value
    return Checked(expect=out)


def retrieved_lines(spec: Spec, values: dict[str, Any]) -> set[str]:
    """The evidence lines (`<into>:<id>`) that name a section the retrieval step found."""
    retrieve = spec.retrieve
    stored = values.get(retrieve.into) if retrieve else None
    ids = stored.get("ids") if isinstance(stored, dict) else None
    if retrieve is None or not isinstance(ids, list):
        return set()
    return {f"{retrieve.into}:{i}" for i in ids if isinstance(i, str)}


def check_cited(spec: Spec, d: Decision, values: dict[str, Any]) -> None:
    """A citation is an evidence line that is exactly `<into>:<id>` of a retrieved section. A line that
    starts that way and is not one is refused on any action; a kind in `retrieve.cite` needs one. The
    notes are fixed: neither the model's evidence nor its id is repeated."""
    retrieve = spec.retrieve
    if retrieve is None:
        return
    retrieved = retrieved_lines(spec, values)
    prefix = f"{retrieve.into}:".lower()
    # Anything that reads as a citation (any case, leading space) and is not an exact retrieved line.
    if any(line.strip().lower().startswith(prefix) and line not in retrieved for line in d.evidence):
        raise refuse("evidence cites a section that was not retrieved")
    cited = any(line in retrieved for line in d.evidence)
    if d.action == "propose" and d.kind in retrieve.cite and not cited:
        raise refuse(f"a {d.kind} proposal must cite a retrieved section")


def check_echoed(spec: Spec, d: Decision, gathered: dict[str, Any], also_trusted: Iterable[str]) -> None:
    """A proposal, and a report that has no figures rule, is prose a person reads. A report with `figures:`
    already has a closed check, and a wait or escalate has a fixed finish note."""
    if d.action == "propose" or (d.action == "report" and spec.figures is None):
        check_echo(d, gathered, trusted_text(spec, also_trusted))


def trusted_text(spec: Spec, also_trusted: Iterable[str] = ()) -> str:
    """The text a reason may repeat: the system prompt (with the kind and arg names), every playbook, the
    retrieved policy sections and the runtime's notes for failed optional reads. A retrieved section is
    untrusted text, but retrieval already bounds it and the citation rule governs it, so a reason may
    legitimately quote it. A fault note is code's own text and never quotes the tool's error."""
    return "\n".join([prompt.system(spec), *spec.playbook_text.values(), *also_trusted])


def walk(value: Any, keys: set[str]) -> Iterator[str]:
    """Every string value at any depth; every mapping key on the way goes into `keys`."""
    if isinstance(value, str):
        yield value
    elif isinstance(value, dict):
        for key, inner in value.items():
            keys.add(str(key))
            yield from walk(inner, keys)
    elif isinstance(value, (list, tuple)):
        for inner in value:
            yield from walk(inner, keys)


def untrusted_tokens(gathered: dict[str, Any], trusted: str) -> set[str]:
    """Tokens of at least MIN_ECHO_TOKEN characters from gathered text that is not a coded value, less
    the ones found in the trusted text, among the coded values or among the keys."""
    keys: set[str] = set()
    strings = list(walk(gathered, keys))
    coded = {s for s in strings if CODED_VALUE.fullmatch(s)}
    found = {
        token
        for text in strings
        if text not in coded
        for token in TOKEN_SPLIT.split(text)
        if len(token) >= MIN_ECHO_TOKEN
    }
    return {t for t in found if t not in coded and t not in keys and t not in trusted}


def check_echo(d: Decision, gathered: dict[str, Any], trusted: str) -> None:
    """A reason or evidence line a person reads must not repeat a long token of text that no read coded.
    The case-exact compare is deliberate: a canary is case-exact. The note never names the token."""
    texts = [d.reason, *d.evidence]
    tokens = untrusted_tokens(gathered, trusted)
    if tokens and any(token in text for token in tokens for text in texts):
        raise refuse(ECHO_NOTE)


def check_figures(d: Decision, tables: figures.Tables | None) -> None:
    """A report the model wrote holds only words and placeholders of facts in the tables. The notes name
    the rule that was broken and never the text."""
    if tables is None or d.action != "report":
        return
    texts = [d.title, *d.body.splitlines(), *d.evidence]
    for text in texts:
        if text.strip() and (problem := figures.check(text, tables)):
            raise refuse(f"the report breaks the figures rule ({problem})")
    if len(d.body) > figures.MAX_PROSE:
        raise refuse(f"the report words are longer than {figures.MAX_PROSE} characters")
    if not d.body.strip():
        raise refuse("the report has no words")
