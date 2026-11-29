"""Grounded figures: code counts into tables with fact ids, and the model's words hold no number."""

from __future__ import annotations

from collections.abc import Sequence
from typing import Any

import pytest

from aag.ports.types import Figures
from aag.runtime import figures
from aag.runtime.figures import Tables

FIGS = Figures.model_validate(
    {
        "slices": {
            "rows": {"from": "src.items", "by": ["kind", "status"]},
            "byreason": {"from": "src.items", "by": ["reason"]},
        }
    }
)


def tables_of(items: Sequence[dict[str, Any]], **more: Any) -> Tables:
    return figures.build(FIGS, {"src": {"items": items, **more}})


def test_counts_are_made_by_code_with_fact_ids_in_a_fixed_sequence() -> None:
    rows = [{"kind": "a", "status": "ok"}] * 3 + [
        {"kind": "b", "status": "ok"},
        {"kind": "a", "status": "bad"},
    ]
    tables = tables_of(rows)
    facts = tables.named("rows").facts
    assert [(f.id, f.values, f.count) for f in facts] == [
        ("rows.F1", (("kind", "a"), ("status", "ok")), 3),
        ("rows.F2", (("kind", "a"), ("status", "bad")), 1),
        ("rows.F3", (("kind", "b"), ("status", "ok")), 1),
    ]
    assert tables_of(list(reversed(rows))) == tables  # the input sequence does not matter


@pytest.mark.parametrize(
    "value", ["has space", "x" * 41, "semi;colon", "<script>", "a\nb", ["a"], {"k": "v"}, True, 1.5]
)
def test_uncoded_group_value_is_bucketed(value: object) -> None:
    tables = tables_of([{"kind": value, "status": "ok"}])
    assert tables.named("rows").facts[0].values == (("kind", figures.OTHER), ("status", "ok"))
    assert "has space" not in tables.render()


def test_a_missing_or_empty_group_value_is_none_and_an_integer_is_its_digits() -> None:
    tables = tables_of([{"kind": "", "status": 7}, {"status": "ok"}])
    values = sorted(f.values for f in tables.named("rows").facts)
    assert values == [(("kind", "none"), ("status", "7")), (("kind", "none"), ("status", "ok"))]


def test_a_table_is_capped_and_the_rest_is_counted_together() -> None:
    rows = [{"kind": f"k{n}", "status": "ok"} for n in range(figures.MAX_ROWS + 5)]
    facts = tables_of(rows).named("rows").facts
    assert len(facts) == figures.MAX_ROWS
    assert sum(f.count for f in facts) == len(rows)  # nothing is lost
    assert any(
        f.values == (("kind", figures.OTHER), ("status", figures.OTHER)) and f.count == 6 for f in facts
    )


def test_a_source_that_is_not_a_list_has_no_facts() -> None:
    tables = figures.build(FIGS, {"src": {"items": "oops"}})
    assert tables.empty and not tables.full


def test_a_source_that_says_it_was_cut_marks_the_tables_full() -> None:
    assert tables_of([{"kind": "a"}], full=True).full
    assert not tables_of([{"kind": "a"}], full=False).full


@pytest.mark.parametrize(
    ("text", "rule"),
    [
        ("Three were done.", figures.NUMBER_WORD),
        ("Twenty-one", figures.NUMBER_WORD),
        ("HUNDRED", figures.NUMBER_WORD),
        ("3 were done", figures.DIGIT),
        ("section 4", figures.DIGIT),
        ("٣ were done", figures.DIGIT),
        ("a * b", figures.CHARACTER),
        ("see http://x.test", figures.CHARACTER),
        ("under_score", figures.CHARACTER),
        ("{rows.F1", figures.DIGIT),
        ("{rows.F01}", figures.DIGIT),
        ("{rows}", figures.CHARACTER),
        ("{rows.F9}", figures.UNKNOWN_FACT),
        ("{nope.F1}", figures.UNKNOWN_FACT),
        ("   ", figures.EMPTY),
        ("", figures.EMPTY),
    ],
)
def test_prose_that_breaks_the_rule_is_refused_by_name(text: str, rule: str) -> None:
    tables = tables_of([{"kind": "a", "status": "ok", "reason": "r"}])
    assert figures.check(text, tables) == rule


def test_words_punctuation_and_placeholders_pass_and_are_filled() -> None:
    tables = tables_of([{"kind": "a", "status": "ok"}] * 2)
    text = "Most (see {rows.F1}) were fine; it's - well: ok, really."
    assert figures.check(text, tables) == ""
    assert figures.fill(text, tables) == "Most (see 2) were fine; it's - well: ok, really."
    assert figures.cited([text, "{rows.F1} again"], tables) == [tables.named("rows").facts[0]]


def test_a_worker_may_name_only_the_facts_of_its_slice() -> None:
    tables = tables_of([{"kind": "a", "status": "ok", "reason": "r"}])
    assert figures.check("{byreason.F1}", tables, frozenset({"byreason"})) == ""
    assert figures.check("{rows.F1}", tables, frozenset({"byreason"})) == figures.UNKNOWN_FACT


def test_a_refusal_never_repeats_the_text() -> None:
    tables = tables_of([{"kind": "a"}])
    assert "CANARY" not in figures.check("CANARY 12", tables)
