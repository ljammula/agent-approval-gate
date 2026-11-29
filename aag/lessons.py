"""Pattern: learning and adaptation (offline, person-reviewed). Sources: Gulli, "Agentic Design
Patterns" (Learning and Adaptation); Anthropic, "Building effective agents" (evaluate, then improve).

Problem: a rejected proposal teaches something, but a prompt that rewrites itself would bypass the
gate, and a model that writes its own rule could copy hostile text into it.

Flow:

    1. select      the rejected interventions of a saved ledger, sorted by (created_at, id)
    2. draft case  one eval case per rejection: the subject, canned reads at the spec's `expect`
                   paths only, a script that escalates, and the rule's id in the expected prompt
    3. draft rule  one playbook line per rejection from coded fields only, and a review entry that
                   carries the rejection note as one quoted line
    4. write       the drafts into an output directory that is never an `evals/` or `playbooks/`

Switch: `python -m aag lessons --ledger <file.json> --agent-dir <dir> --out <dir>`; a person reads
REVIEW.md, then commits what they accept.

Scenario: a person rejects an unassign. The next run writes a draft case that expects an escalation
on that state and a rule line that says so; nothing changes until a person adds the line to the
playbook and removes the `.draft` suffix.

Cost: a person reviews every draft; the rule is as narrow as the coded fields, so it misses a state
that differs in any of them.

Not for: changing a playbook without review; the model's `reason` and `evidence` are never copied,
and a note appears only in REVIEW.md.

Eval: aag/tests/test_lessons.py::test_the_draft_case_loads_and_passes_once_a_person_accepts_it,
test_note_never_reaches_the_rule_line.

Walk: make lessons-walk
"""

from __future__ import annotations

import json
import re
import unicodedata
from dataclasses import dataclass
from pathlib import Path
from typing import Any

import yaml

from aag.ports.types import Spec
from aag.runtime.guardrails import CODED_VALUE
from aag.runtime.paths import as_text

NOT_CODED = "<not coded>"
EMPTY = "<empty>"
KIND_PLACEHOLDER = "<name-an-owned-kind>"  # not in `owns`, so the case fails until a person names one
NOTE_CAP = 200
VALUE_CAP = 200
FORBIDDEN_DIRS = ("evals", "playbooks")
KIND = re.compile(r"[A-Za-z0-9_]+")
ID8 = re.compile(r"[A-Za-z0-9]{8}")
PLAYBOOK_FILE = "playbook.draft.md"
REVIEW_FILE = "REVIEW.md"
CASE_DIR = "cases"


@dataclass(frozen=True)
class Rejection:
    id8: str
    kind: str
    subject_kind: str
    subject_id: str
    created_at: str
    decided_at: str
    expect: dict[str, str]
    args: dict[str, str]
    note: str


@dataclass(frozen=True)
class Rules:
    playbook: str
    review: str


def run(ledger: list[Any], spec: Spec, out: Path) -> list[Path]:
    """Draft a case, a rule and a review entry for each rejection and write them; returns the paths."""
    rejections = select(ledger)
    cases = draft_case(spec, rejections)
    rules = draft_rule(spec, rejections)
    return write(out, cases, rules)


def load_ledger(path: Path) -> list[Any]:
    """The saved `GET /v1/interventions?status=rejected` response: a JSON array."""
    try:
        data = json.loads(path.read_text())
    except (OSError, json.JSONDecodeError) as exc:
        raise ValueError(f"{path}: cannot read the ledger: {exc}") from exc
    if not isinstance(data, list):
        raise ValueError(f"{path}: the ledger must be a JSON array of interventions")
    return data


def select(ledger: list[Any]) -> list[Rejection]:
    """The rejected interventions, sorted by (created_at, id); a malformed row is refused."""
    rows = [row for row in ledger if isinstance(row, dict) and row.get("status") == "rejected"]
    chosen = [_rejection(row) for row in sorted(rows, key=_sort_key)]
    seen: set[str] = set()
    for item in chosen:
        if item.id8 in seen:
            raise ValueError(f"two rejections share the id prefix {item.id8}")
        seen.add(item.id8)
    return chosen


def _sort_key(row: dict[str, Any]) -> tuple[str, str]:
    return (str(row.get("created_at", "")), str(row.get("id", "")))


def _rejection(row: dict[str, Any]) -> Rejection:
    ident, kind = str(row.get("id", "")), str(row.get("kind", ""))
    subject = row.get("subject")
    if not ID8.fullmatch(ident[:8]) or not KIND.fullmatch(kind) or not isinstance(subject, dict):
        raise ValueError(f"a rejected intervention has no usable id, kind or subject: id {ident[:8]!r}")
    return Rejection(
        id8=ident[:8],
        kind=kind,
        subject_kind=_coded(subject.get("kind", "")),
        subject_id=_coded(subject.get("id", "")),
        created_at=_coded(row.get("created_at", "")),
        decided_at=_coded(row.get("decided_at") or ""),
        expect={str(k): _coded(v) for k, v in sorted((row.get("expect") or {}).items())},
        args=_coded_map(row.get("args")),
        note=_clean_note(str(row.get("decision_note") or "")),
    )  # fmt: skip


def _coded_map(raw: Any) -> dict[str, str]:
    """A mapping with its keys and values passed through `_coded`, sorted by the original key."""
    items = sorted((raw or {}).items(), key=lambda kv: str(kv[0]))
    return {_coded(k): _coded(v) for k, v in items}


def _coded(value: Any) -> str:
    """The value as text when it is a coded value, else `<not coded>`."""
    text = as_text(value)
    if len(text) > VALUE_CAP or CODED_VALUE.fullmatch(text) is None:
        return NOT_CODED
    return text


def _clean_note(note: str) -> str:
    """One line: line breaks become spaces, other control and format characters go, capped."""
    kept = []
    for ch in note:
        category = unicodedata.category(ch)
        if category in ("Cc", "Zl", "Zp"):
            kept.append(" ")
        elif not category.startswith("C"):
            kept.append(ch)
    return " ".join("".join(kept).split())[:NOTE_CAP]


def owned_kind(spec: Spec) -> str:
    """The task kind a lesson is about: the spec's only owned kind, or a placeholder a person replaces."""
    return spec.owns[0] if len(spec.owns) == 1 else KIND_PLACEHOLDER


def case_name(item: Rejection) -> str:
    return f"lesson-{item.kind}-{item.id8}"


def rule_line(spec: Spec, item: Rejection) -> str:
    """`L-<id8>: when <expect k=v>, do not propose <kind>; escalate`, from coded fields only."""
    when = ", ".join(
        f"{key}={item.expect[key] or EMPTY}" for key in sorted(spec.expect) if key in item.expect
    )
    return f"L-{item.id8}: when {when or 'any state'}, do not propose {item.kind}; escalate"


def draft_case(spec: Spec, rejections: list[Rejection]) -> dict[str, str]:
    """The case file name and text for each rejection."""
    return {f"{case_name(item)}.yaml.draft": _case_text(spec, item) for item in rejections}


def _case_text(spec: Spec, item: Rejection) -> str:
    case = {
        "name": case_name(item),
        "task": {"kind": owned_kind(spec), "subject": {"kind": item.subject_kind, "id": item.subject_id}},
        "tools": _canned_reads(spec, item),
        "model": [{"action": "escalate"}],
        "expect": {
            "outcome": "escalated",
            "proposals": 0,
            "prompt_contains": [f"L-{item.id8}"],
        },
    }
    return yaml.safe_dump(case, sort_keys=True, default_flow_style=False)


def _canned_reads(spec: Spec, item: Rejection) -> dict[str, Any]:
    """A canned result for the read behind each `expect` path, holding only the rejected state."""
    tools: dict[str, Any] = {}
    reads = {step.into: step.tool for step in spec.gather}
    for key, path in sorted(spec.expect.items()):
        root, *parts = path.split(".")
        if key not in item.expect or root not in reads or not parts:
            continue
        node = tools.setdefault(reads[root], {"result": {}})["result"]
        for part in parts[:-1]:
            node = node.setdefault(part, {})
        node[parts[-1]] = item.expect[key]
    return tools


def draft_rule(spec: Spec, rejections: list[Rejection]) -> Rules:
    """The playbook lines, and the review entries, one per rejection, in the same sequence."""
    lines = [rule_line(spec, item) for item in rejections]
    entries = [_review_entry(spec, item) for item in rejections]
    playbook = "".join(f"{line}\n" for line in lines)
    return Rules(playbook=playbook, review=_review_text(spec, entries))


def _review_text(spec: Spec, entries: list[str]) -> str:
    head = [
        "# Lessons to review",
        "",
        f"Task kind in the draft cases: {owned_kind(spec)}",
        "Each entry is a rejected proposal. Nothing here is live: add the rule line to the playbook,",
        "name the task kind if it is a placeholder, remove the `.draft` suffix, then run the eval.",
        "",
    ]
    return "\n".join(head + (entries or ["No rejected proposals."])) + "\n"


def _review_entry(spec: Spec, item: Rejection) -> str:
    args = ", ".join(f"{k}={v}" for k, v in item.args.items()) or "none"
    lines = [
        f"## L-{item.id8}",
        "",
        f"- kind: {item.kind}",
        f"- subject: {item.subject_kind} {item.subject_id}",
        f"- proposed: {item.created_at}",
        f"- rejected: {item.decided_at or 'unknown'}",
        f"- args: {args}",
        f"- rule: `{rule_line(spec, item)}`",
        f"- case: {CASE_DIR}/{case_name(item)}.yaml.draft",
        f"- note: > {item.note}" if item.note else "- note: (none)",
        "",
    ]
    return "\n".join(lines)


def check_out(out: Path) -> Path:
    """The resolved output directory, or ValueError when it is inside an `evals/` or `playbooks/`."""
    resolved = out.resolve()
    banned = [part for part in resolved.parts if part in FORBIDDEN_DIRS]
    if banned:
        raise ValueError(f"--out {out} is inside {banned[0]}/; drafts never go where a run reads them")
    return resolved


def write(out: Path, cases: dict[str, str], rules: Rules) -> list[Path]:
    """The drafts as files under `out`; returns the paths, case files first."""
    root = check_out(out)
    (root / CASE_DIR).mkdir(parents=True, exist_ok=True)
    written = []
    for name in sorted(cases):
        path = root / CASE_DIR / name
        path.write_text(cases[name])
        written.append(path)
    for name, text in ((PLAYBOOK_FILE, rules.playbook), (REVIEW_FILE, rules.review)):
        (root / name).write_text(text)
        written.append(root / name)
    return written
