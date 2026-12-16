"""Parse and schema-check the model's JSON answer. One try: a bad answer is a fault, not a retry."""

from __future__ import annotations

import json
import re
from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field, ValidationError

from aag.ports.types import Spec
from aag.runtime.faults import BAD_JSON, AgentFault

FENCE = re.compile(r"^```(?:json)?\s*(.*?)\s*```$", re.DOTALL)


class Decision(BaseModel):
    """What the model may answer. Which fields are required depends on `action`."""

    model_config = ConfigDict(extra="forbid")

    action: Literal["propose", "wait", "escalate", "report"]
    kind: str = ""
    reason: str = ""
    evidence: list[str] = Field(default_factory=list)
    args: dict[str, Any] = Field(default_factory=dict)
    title: str = ""
    body: str = ""
    note: str = ""
    note_code: Literal["untrusted_instruction", "missing_data", "state_changed", "other"] | None = None


class CodeEscalation(Decision):
    """An escalation code wrote itself, with no model call: its note is code's own text, so it is
    kept. The model's answer is never parsed into this type."""

    fixed_note: str = ""


def answer_schema() -> dict[str, Any]:
    return Decision.model_json_schema()


def parse(text: str, spec: Spec) -> Decision:
    """The model's answer as a Decision, or AgentFault(bad_json)."""
    body = text.strip()
    fenced = FENCE.match(body)
    if fenced:
        body = fenced.group(1)
    try:
        decision = Decision.model_validate(json.loads(body))
    except json.JSONDecodeError as exc:
        raise AgentFault(BAD_JSON, f"the answer is not JSON: {exc.msg}") from exc
    except RecursionError as exc:  # nested too deep for the decoder
        raise AgentFault(BAD_JSON, "the answer is not JSON: nested too deeply") from exc
    except ValidationError as exc:
        err = exc.errors()[0]
        raise AgentFault(
            BAD_JSON, f"the answer does not match the schema at {_where(err['loc'])}: {err['msg']}"
        ) from exc
    _check_action(decision, spec)
    return decision


def _where(loc: tuple[int | str, ...]) -> str:
    """The field a schema error is at, named only when each part is a field of Decision or a list
    index: an extra field's name is the model's own text."""
    known = all(isinstance(part, int) or part in Decision.model_fields for part in loc)
    return str(loc) if known else "<unknown field>"


def _check_action(d: Decision, spec: Spec) -> None:
    problem = _problem(d, spec)
    if problem:
        raise AgentFault(BAD_JSON, f"the answer does not match the schema: {problem}")


def _problem(d: Decision, spec: Spec) -> str:
    if d.action == "propose":
        if spec.output != "proposal":
            return "this agent writes reports, not proposals"
        return "propose needs kind and reason" if not (d.kind and d.reason) else ""
    if d.action == "report":
        if spec.output != "report":
            return "this agent writes proposals, not reports"
        return "report needs title and body" if not (d.title and d.body) else ""
    return ""


def note_of(d: Decision) -> str:
    """The sentence a wait or escalate finishes with: fixed text, never the model's words. Its own
    explanation stays in the trace; only the closed `note_code` is named."""
    if isinstance(d, CodeEscalation):
        return d.fixed_note
    verb = "chose to wait" if d.action == "wait" else "escalated"
    why = f" ({d.note_code})" if d.note_code else ""
    return f"the agent {verb}{why}; its explanation is in the trace"
