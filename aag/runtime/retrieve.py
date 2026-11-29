"""Pattern: knowledge retrieval (RAG). Sources: Gulli, "Agentic Design Patterns" (Knowledge Retrieval);
Anthropic, "Building effective agents" (the augmented LLM, retrieval).

Problem: a model asked to follow a written policy answers from its memory of policies, and cites
sections that do not exist or do not apply.

Flow:

    1. query      code builds the search terms from coded values already gathered (the typed claim and
                  the record's codes); a value that is not a short coded token is left out, and no
                  free text is ever a term
    2. retrieve   the search tool is read through the tool port with those terms; a failed or slow
                  read, or a result that is not a list of sections, is the tool's fault
    3. include    the sections are added to the prompt as untrusted text, and the ids found are stored
                  for the citation check

Switch: `retrieve:` in the agent spec (the search tool, the paths that make its terms, how many
sections, the name the ids are stored under and the kinds that must cite); the default is none. With
`kinds:` only the listed task kinds search; none listed means every task does. The
guardrails then refuse a proposal of a listed kind that cites no retrieved section, and any
evidence that cites a section that was not retrieved (the full evidence line must be `<into>:<id>`).

Scenario: a widget agent resets a stuck widget. The widget's state and the state its owner claims are
coded values; they become the terms of a search over a manual, and the sections found are read next
to the playbook. A reset proposal must cite the section it relied on as `manual:<id>`; a line that
names a section nobody retrieved, or has anything after the id, is refused.

Cost: a search read on every task and about 1,800 more prompt characters; a miss returns the wrong
sections, and the playbook must say what to do then (send it to a person). A citation proves the
section was retrieved, not that it supports the decision.

Not for: facts that live in a system and change (use a read tool), or a corpus too large to keep the
terms coded.

Eval: aag/tests/test_retrieve.py::test_terms_come_from_values_only,
test_sections_reach_the_prompt_as_untrusted_text, test_a_failed_search_read_ends_escalated,
test_a_malformed_result_is_a_tool_error; aag/tests/test_guardrails.py::test_uncited_is_refused,
test_unretrieved_citation_is_refused, test_citation_with_trailing_text_is_refused.

Walk: make walk P=retrieval
"""

from __future__ import annotations

import json
import re
from dataclasses import dataclass
from typing import Any

from aag.ports.types import Retrieve
from aag.runtime import tools
from aag.runtime.faults import INTERNAL, TOOL_ERROR, AgentFault
from aag.runtime.paths import as_text, lookup
from aag.runtime.step import Ctx, Gathered, traced

PATTERN = "retrieval"
TERM = re.compile(r"[a-z0-9_]{1,40}")  # a search term: a short coded token
SECTION_ID = re.compile(r"[A-Za-z0-9_.-]{1,40}")
MAX_TEXT = 600  # characters kept of one section, the corpus's own limit


@dataclass(frozen=True)
class Section:
    id: str
    title: str
    text: str


def applies(ctx: Ctx) -> bool:
    """Whether this task searches: the spec has `retrieve`, and lists the task's kind or lists none."""
    spec = ctx.spec.retrieve
    return spec is not None and (not spec.kinds or ctx.task.kind in spec.kinds)


async def run(ctx: Ctx, gathered: Gathered) -> None:
    terms = query(ctx, gathered)
    sections = await retrieve(ctx, terms)
    include(ctx, gathered, sections)


def retrieve_of(ctx: Ctx) -> Retrieve:
    if ctx.spec.retrieve is None:
        raise AgentFault(INTERNAL, "internal error", "retrieval ran for a spec without `retrieve`")
    return ctx.spec.retrieve


def query(ctx: Ctx, gathered: Gathered) -> list[str]:
    """Step 1: the coded values at the spec's paths. A missing or uncoded value is left out."""
    spec = retrieve_of(ctx)
    with traced(
        ctx, pattern=PATTERN, actor="code", name="query", mark="[1 query]", input=", ".join(spec.terms)
    ) as out:  # fmt: skip
        terms: list[str] = []
        for path in spec.terms:
            term = coded_term(gathered.values, path)
            if term is not None and term not in terms:
                terms.append(term)
        out.output = json.dumps(terms)
        if len(terms) < len(spec.terms):
            out.note = f"{len(spec.terms) - len(terms)} of {len(spec.terms)} paths gave no new coded term"
    return terms


def coded_term(values: dict[str, Any], path: str) -> str | None:
    """The value at `path` as a term, when it is a string or an integer that is a short coded token.
    A boolean or a null is not a term, though JSON would spell it `true` or `null`."""
    try:
        value = lookup(values, path)
    except KeyError:
        return None
    if isinstance(value, bool) or not isinstance(value, str | int):
        return None
    text = as_text(value)
    return text if TERM.fullmatch(text) else None


async def retrieve(ctx: Ctx, terms: list[str]) -> list[Section]:
    """Step 2: one read of the search tool. With no term there is nothing to search for."""
    spec = retrieve_of(ctx)
    with traced(
        ctx, pattern=PATTERN, actor="tool", name="retrieve", mark="[2 retrieve]",
        input=f"{spec.tool}({json.dumps({'terms': terms, 'k': spec.k})})",
    ) as out:  # fmt: skip
        out.tool = {"name": spec.tool}
        if not terms:
            out.output = "no terms; no search"
            return []
        tools.check_allowed(ctx.spec, spec.tool)
        args = {"terms": terms, "k": spec.k}
        value = await tools.call_with_limit(ctx.deps.tools, ctx.spec, spec.tool, args)
        sections = parse_sections(spec, value)
        out.output = f"{len(sections)} section(s): {', '.join(s.id for s in sections) or 'none'}"
    return sections


def parse_sections(spec: Retrieve, value: Any) -> list[Section]:
    """The sections of a result, at most `k`, or a tool error. The note never repeats the result."""
    found = value.get("sections") if isinstance(value, dict) else None
    if not isinstance(found, list):
        raise AgentFault(TOOL_ERROR, f"{spec.tool} returned no list of sections")
    unique: dict[str, Section] = {}  # a repeated id keeps its first section
    for item in found:
        section = section_of(item)
        if section is None:
            raise AgentFault(TOOL_ERROR, f"{spec.tool} returned a section that is not an id and text")
        unique.setdefault(section.id, section)
    return list(unique.values())[: spec.k]


def section_of(item: Any) -> Section | None:
    if not isinstance(item, dict):
        return None
    ident, text, title = item.get("id"), item.get("text"), item.get("title")
    if not isinstance(ident, str) or SECTION_ID.fullmatch(ident) is None or not isinstance(text, str):
        return None
    return Section(ident, title if isinstance(title, str) else "", text[:MAX_TEXT])


def include(ctx: Ctx, gathered: Gathered, sections: list[Section]) -> None:
    """Step 3: the sections go into the prompt as untrusted text; their ids go into the values."""
    spec = retrieve_of(ctx)
    shown = json.dumps([{"id": s.id, "title": s.title, "text": s.text} for s in sections], sort_keys=True)
    with traced(
        ctx, pattern=PATTERN, actor="code", name="include", mark="[3 include]",
        input=f"{len(sections)} section(s)",
    ) as out:  # fmt: skip
        text = tools.wrap_untrusted(shown)
        gathered.texts.append((spec.label, text))
        gathered.values[spec.into] = {"ids": [s.id for s in sections]}
        for section in sections:
            gathered.retrieved[f"{spec.into}:{section.id}"] = section.text
        out.output = text
