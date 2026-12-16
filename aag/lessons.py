"""Pattern: learning and adaptation (offline, person-reviewed). Sources: Gulli, "Agentic Design
Patterns" (Learning and Adaptation); Anthropic, "Building effective agents" (evaluate, then improve).

Problem: a rejected proposal teaches something, but a prompt that rewrites itself would bypass the
gate, and a model that writes its own rule could copy hostile text into it.

Flow:

    1. select      the rejected interventions of a saved ledger, sorted by (created_at, id)
    2. draft case  one eval case per distinct (kind, state): the subject, canned reads at the spec's `expect`
                   paths only, a script that escalates, and the rule's id in the expected prompt
    3. draft rule  one playbook line per distinct (kind, state) from coded fields only, and a review
                   entry that lists each rejection with its note in a code span
    4. write       the drafts into an empty output directory, never the agent's `evals/` or `playbooks/`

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
import shutil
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
NOT_DRAFTED = "not drafted: a value is not coded"


@dataclass(frozen=True)
class Rejection:
    id8: str
    kind: str
    subject_kind: str
    subject_id: str
    created_at: str
    decided_at: str
    expect: dict[str, str]
    args: list[tuple[str, str]]
    note: str


@dataclass(frozen=True)
class Lesson:
    """The rejections of one kind on one expected state; the earliest names the rule and the case."""

    id8: str
    kind: str
    subject_kind: str
    subject_id: str
    expect: dict[str, str]  # only the spec's `expect` keys
    members: list[Rejection]

    @property
    def drafted(self) -> bool:
        """A rule is written only when every value in it is coded."""
        return NOT_CODED not in (self.subject_kind, self.subject_id, *self.expect.values())


@dataclass(frozen=True)
class Rules:
    playbook: str
    review: str


def run(ledger: list[Any], spec: Spec, out: Path, agent_dir: Path, force: bool = False) -> list[Path]:
    """Draft a case, a rule and a review entry for each lesson and write them; returns the paths."""
    rejections = select(ledger)
    cases = draft_case(spec, rejections)
    rules = draft_rule(spec, rejections)
    return write(out, cases, rules, agent_dir, force)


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
        if item.id8.lower() in seen:
            raise ValueError(f"two rejections share the id prefix {item.id8} (compared without case)")
        seen.add(item.id8.lower())
    return chosen


def _sort_key(row: dict[str, Any]) -> tuple[str, str]:
    return (str(row.get("created_at", "")), str(row.get("id", "")))


def _rejection(row: dict[str, Any]) -> Rejection:
    ident, kind = str(row.get("id", "")), str(row.get("kind", ""))
    subject = row.get("subject")
    if not ID8.fullmatch(ident[:8]) or not KIND.fullmatch(kind) or not isinstance(subject, dict):
        raise ValueError(f"a rejected intervention has no usable id, kind or subject: id {ident[:8]!r}")
    expect, args = row.get("expect") or {}, row.get("args") or {}
    for name, value in (("expect", expect), ("args", args)):
        if not isinstance(value, dict):
            raise ValueError(f"rejected intervention {ident[:8]}: {name} must be an object")
    return Rejection(
        id8=ident[:8],
        kind=kind,
        subject_kind=_coded(subject.get("kind", "")),
        subject_id=_coded(subject.get("id", "")),
        created_at=_coded(row.get("created_at", "")),
        decided_at=_coded(row.get("decided_at") or ""),
        expect={str(k): _coded(v) for k, v in sorted(expect.items())},
        args=_coded_pairs(args),
        note=_clean_note(str(row.get("decision_note") or "")),
    )  # fmt: skip


def _coded_pairs(raw: dict[Any, Any]) -> list[tuple[str, str]]:
    """The pairs sorted by the original key; each key that is not coded gets its own number."""
    pairs, uncoded = [], 0
    for key, value in sorted(raw.items(), key=lambda kv: str(kv[0])):
        text = _coded(key)
        if text == NOT_CODED:
            uncoded += 1
            text = f"<not coded {uncoded}>"
        pairs.append((text, _coded(value)))
    return pairs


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


def group(spec: Spec, rejections: list[Rejection]) -> list[Lesson]:
    """One lesson per (kind, expected state), in the sequence of its earliest rejection."""
    found: dict[tuple[str, tuple[tuple[str, str], ...]], list[Rejection]] = {}
    for item in rejections:
        state = tuple((k, item.expect[k]) for k in sorted(spec.expect) if k in item.expect)
        found.setdefault((item.kind, state), []).append(item)
    lessons = []
    for (kind, state), members in found.items():
        first = members[0]
        lessons.append(Lesson(first.id8, kind, first.subject_kind, first.subject_id, dict(state), members))
    return lessons


def case_name(item: Lesson | Rejection) -> str:
    return f"lesson-{item.kind}-{item.id8}"


def rule_line(item: Lesson) -> str:
    """`L-<id8>: when <expect k=v>, do not propose <kind>; escalate`, from coded fields only."""
    when = ", ".join(f"{key}={value or EMPTY}" for key, value in sorted(item.expect.items()))
    return f"L-{item.id8}: when {when or 'any state'}, do not propose {item.kind}; escalate"


def draft_case(spec: Spec, rejections: list[Rejection]) -> dict[str, str]:
    """The case file name and text for each drafted lesson."""
    _check_paths(spec)
    drafted = [item for item in group(spec, rejections) if item.drafted]
    return {f"{case_name(item)}.yaml.draft": _case_text(spec, item) for item in drafted}


def _check_paths(spec: Spec) -> None:
    """No `expect` path may be, or sit inside, another: one canned read cannot hold both."""
    paths = {key: tuple(path.split(".")) for key, path in spec.expect.items()}
    for key, path in paths.items():
        for other_key, other in paths.items():
            if key != other_key and other[: len(path)] == path:
                raise ValueError(f"spec expect paths conflict: {key!r} and {other_key!r}")


def _case_text(spec: Spec, item: Lesson) -> str:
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


def _canned_reads(spec: Spec, item: Lesson) -> dict[str, Any]:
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
    """The playbook lines (drafted lessons only) and a review entry for every lesson."""
    lessons = group(spec, rejections)
    playbook = "".join(f"{rule_line(item)}\n" for item in lessons if item.drafted)
    entries = [_review_entry(item) for item in lessons]
    return Rules(playbook=playbook, review=_review_text(spec, entries))


def _review_text(spec: Spec, entries: list[str]) -> str:
    head = [
        "# Lessons to review",
        "",
        f"Task kind in the draft cases: {owned_kind(spec)}",
        "Each entry is a lesson with the rejections behind it. Nothing here is live: add the rule line to",
        "the playbook, name the task kind if it is a placeholder, remove the `.draft` suffix, then run the",
        "eval. A note is a person's free text, shown inside a code span: never paste it into a playbook.",
        "",
    ]
    return "\n".join(head + (entries or ["No rejected proposals."])) + "\n"


def _note_span(note: str) -> str:
    """The note as an inline code span, prefixed `note:`; a backtick in it becomes an apostrophe."""
    return f"`note: {note.replace(chr(96), chr(39))}`"


def _review_entry(item: Lesson) -> str:
    if item.drafted:
        head = [f"## L-{item.id8}", "", f"- rule: `{rule_line(item)}`"]
        head.append(f"- case: {CASE_DIR}/{case_name(item)}.yaml.draft")
    else:
        head = [f"## L-{item.id8} ({NOT_DRAFTED})", "", f"- kind: {item.kind}", f"- rule: {NOT_DRAFTED}"]
    lines = [*head, "- rejections:"]
    for r in item.members:
        args = ", ".join(f"{k}={v}" for k, v in r.args) or "none"
        lines.append(
            f"  - rejection {r.id8}: {r.subject_kind} {r.subject_id}, proposed {r.created_at}, "
            f"rejected {r.decided_at or 'unknown'}, args {args}"
        )
        lines.append(f"    - {_note_span(r.note)}" if r.note else "    - (no note)")
    return "\n".join([*lines, ""])


def check_out(out: Path, agent_dir: Path) -> Path:
    """The resolved output directory, or ValueError when it is, or is inside, the agent's `evals/` or
    `playbooks/` (both resolved, so a symlink into one is refused)."""
    resolved, base = out.resolve(), agent_dir.resolve()
    for name in FORBIDDEN_DIRS:
        banned = base / name
        if resolved == banned or banned in resolved.parents:
            raise ValueError(
                f"--out {out} is inside the agent's {name}/; drafts never go where a run reads them"
            )
    return resolved


def write(out: Path, cases: dict[str, str], rules: Rules, agent_dir: Path, force: bool = False) -> list[Path]:
    """The drafts as files under `out`; returns the paths, case files first. A non-empty `out` is
    refused unless `force`, which clears its `cases/` first."""
    root = check_out(out, agent_dir)
    if root.exists() and any(root.iterdir()):
        if not force:
            raise ValueError(f"--out {out} is not empty; pass --force to replace its {CASE_DIR}/ and files")
        shutil.rmtree(root / CASE_DIR, ignore_errors=True)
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
