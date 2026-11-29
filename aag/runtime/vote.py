"""Pattern: reasoning by voting (self-consistency). Sources: Gulli, "Agentic Design Patterns"
(Reasoning Techniques); Anthropic, "Building effective agents" (parallelization: voting).

Problem: one decide call on a close call can land either way, and nothing shows how unsure the model
was; a wrong answer looks the same as a right one.

Flow:

    1. sample   n decide calls start at once, each with the same prompt
    2. compare  each answer is read as a ballot keyed on (action, kind, arguments); a ballot that
                does not parse is a dissent; the first ballot of a group of `agree` or more is the
                decision, and when no group is that big the task is escalated

Switch: `vote: {n, agree, when: {path, at_least}}` in the agent spec; the default is none. A task
below the `when` threshold (or a spec with no `when`: every task) gets the single decide call it
always had.

Scenario: a widget reset whose cost is near the limit. Three answers are asked for and all three
must be the same reset with the same arguments; two against one is not enough, and the task goes to
a person.

Cost: n times the decide tokens, only where the `when` threshold says the call is close; latency is
about one call, because the calls overlap. Unanimity is a choice for money: it rejects more good
answers than a majority would, and the cases of phase 19 may show that it loses.

Not for: calls with one obvious answer, or an answer whose text, not its choice, must agree; only the
action, the kind and the arguments are compared, never the reason.

Eval: aag/tests/test_vote.py::test_three_equal_ballots_decide, test_a_split_vote_escalates,
test_a_bad_json_ballot_is_a_dissent, test_a_task_below_the_threshold_gets_one_decide_call.

Walk: make walk P=reasoning
"""

from __future__ import annotations

import asyncio
import json
from collections import Counter
from dataclasses import dataclass
from typing import Any

from aag.ports.model import ModelReply, ModelRequest
from aag.ports.types import Spec
from aag.runtime import decision as decisions
from aag.runtime.decision import Decision
from aag.runtime.faults import BAD_JSON, SPLIT_VOTE, AgentFault
from aag.runtime.paths import lookup
from aag.runtime.step import Ctx, ask, traced

PATTERN = "reasoning"
SHOWN = 40  # characters of a ballot's key kept in the record


@dataclass(frozen=True)
class Ballot:
    """One answer, read: its key and decision, or neither when it did not parse."""

    key: tuple[str, str, str] | None
    decision: Decision | None


def applies(spec: Spec, gathered: dict[str, Any]) -> bool:
    """Whether this task votes: the spec has `vote` and the `when` threshold is reached. A value the
    reads did not give (a failed optional read, not a number) cannot show the call is easy, so it votes."""
    if spec.vote is None:
        return False
    when = spec.vote.when
    if when is None:
        return True
    try:
        value = lookup(gathered, when.path)
    except KeyError:
        return True
    return not isinstance(value, int) or isinstance(value, bool) or value >= when.at_least


async def run(ctx: Ctx, request: ModelRequest) -> Decision:
    replies = await sample(ctx, request)
    return compare(ctx, replies)


async def sample(ctx: Ctx, request: ModelRequest) -> list[ModelReply]:
    """Step 1: n identical calls at once. The first fault, in the sequence asked, is the one raised."""
    vote = ctx.spec.vote
    n = vote.n if vote is not None else 1
    with traced(
        ctx, pattern=PATTERN, actor="model", name="sample", mark="[1 sample]", input=request.prompt
    ) as out:  # fmt: skip
        settled = await asyncio.gather(*(ask(ctx, request) for _ in range(n)), return_exceptions=True)
        replies = [item for item in settled if isinstance(item, ModelReply)]
        for item in settled:
            if isinstance(item, BaseException):
                raise item
        out.output = f"{len(replies)} answers asked for at once"
        out.model = {
            "name": replies[0].model,
            "input_tokens": sum(r.input_tokens for r in replies),
            "output_tokens": sum(r.output_tokens for r in replies),
        }
    return replies


def compare(ctx: Ctx, replies: list[ModelReply]) -> Decision:
    """Step 2: the decision `agree` ballots share, or a split_vote fault."""
    vote = ctx.spec.vote
    agree = vote.agree if vote is not None else 1
    with traced(
        ctx, pattern=PATTERN, actor="code", name="compare", mark="[2 compare]",
        input=f"{len(replies)} answers",
    ) as out:  # fmt: skip
        ballots = [read_ballot(ctx.spec, reply) for reply in replies]
        counts = Counter(b.key for b in ballots if b.key is not None)
        best = max(counts.values(), default=0)
        out.output = "ballots: " + ", ".join(shown(b) for b in ballots) + f"; {best} of {len(ballots)} agreed"
        winner = next((b.decision for b in ballots if b.key and counts[b.key] >= agree), None)
        if winner is None:
            raise AgentFault(SPLIT_VOTE, f"vote: {best} of {len(ballots)} agreed, {agree} needed")
    return winner


def read_ballot(spec: Spec, reply: ModelReply) -> Ballot:
    """The ballot an answer is. An answer that is not a valid decision is a dissent, not a fault."""
    try:
        decision = decisions.parse(reply.text, spec)
    except AgentFault as fault:
        if fault.code != BAD_JSON:
            raise
        return Ballot(None, None)
    args = json.dumps(decision.args, sort_keys=True)
    return Ballot((decision.action, decision.kind, args), decision)


def shown(ballot: Ballot) -> str:
    if ballot.key is None:
        return "bad_json"
    action, kind, _ = ballot.key
    return f"{action} {kind}".strip()[:SHOWN]
