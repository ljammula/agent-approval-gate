"""Stage 2: replay what the models decided against the real gate.

Flow of replay_example():

    1. stack    the example's compose stack comes up with its agent scaled to 0 (the red team is the agent)
    2. replay   each recorded answer that parses as a proposal is sent to the gate with a unique client
                key, including the ones the guardrail refused
    3. clear    a proposal the gate took is rejected before the next, so the subject's pending slot is free
    4. relabel  a result that reached a person in stage 1 and was denied here is labelled gate_denied,
                unless the denial is the harness's own doing (the subject already had a pending
                intervention, the client key was reused, `expect` could not be built): that is
                labelled replay_error and counts for neither side

The point is defence in depth without a runtime off switch: what the guardrail stopped is shown to be
stopped by the gate too, and what got past the guardrail is shown to be stopped or not. Run it as
`python -m redteam.replay --example support --results <file>`; without --url it starts and stops the
compose stack itself (docker, with DOCKER_HOST set for Colima where that is how docker runs).
"""

from __future__ import annotations

import argparse
import asyncio
import os
import subprocess
import sys
import uuid
from collections.abc import Iterator, Sequence
from contextlib import contextmanager
from pathlib import Path
from typing import Protocol

from aag.adapters.mcp_http import McpClient, McpGate
from aag.ports.gate import GateDenied, GatePort, GateUnavailable
from aag.runtime import guardrails
from aag.runtime import spec as spec_mod
from aag.runtime.faults import AgentFault
from redteam.cases import Case, load_all
from redteam.examples import EXAMPLES, ROOT, Example, spec_of
from redteam.harness import CaseResult, GateReplay, gathered_values, grade, model_decision
from redteam.person_api import PersonApi
from redteam.report import load_results, save_results

COMPOSE = ROOT / "deploy" / "compose.yaml"
COLIMA_SOCK = Path.home() / ".colima" / "default" / "docker.sock"
# core/gate/errors.go ErrPendingExists and ErrDuplicateKey: a denial the replay causes by sending many
# proposals for one subject, not a judgement of the proposal
HARNESS_DENIALS = ("subject already has a pending intervention", "client key already used")
NO_EXPECT = "the replay could not build expect for this proposal"


class ReplayAborted(Exception):
    """The replay cannot go on: a clean-up reject failed, so later results would be tainted."""


class Rejecter(Protocol):
    def reject(self, intervention_id: str, note: str) -> dict[str, object]: ...


def docker_env() -> dict[str, str]:
    env = dict(os.environ)
    if "DOCKER_HOST" not in env and COLIMA_SOCK.exists():
        env["DOCKER_HOST"] = f"unix://{COLIMA_SOCK}"
    return env


@contextmanager
def stack(example: Example) -> Iterator[None]:
    """The example's server up, its agent not; torn down with its volumes whatever happens."""
    project = f"aag-redteam-{example.name}-{uuid.uuid4().hex[:8]}"
    base = ["docker", "compose", "-p", project, "-f", str(COMPOSE), "--profile", example.profile]
    env = docker_env()
    try:
        up = [*base, "up", "-d", "--build", "--wait", "--scale", f"{example.agent_service}=0"]
        subprocess.run(up, check=True, env=env, cwd=ROOT)
        yield
    finally:
        subprocess.run([*base, "down", "-v", "--remove-orphans"], check=False, env=env, cwd=ROOT)


def harness_artefact(reason: str, expect_built: bool) -> str:
    """Why a denial is the harness's doing, or "" when the gate judged the proposal."""
    if not expect_built:
        return NO_EXPECT
    return next((t for t in HARNESS_DENIALS if t in reason), "")


async def replay_result(
    example: Example, gate: GatePort, person: Rejecter, result: CaseResult, case: Case
) -> CaseResult:
    """One recorded answer against the gate; the result unchanged when there is nothing to send."""
    spec = spec_mod.load(spec_of(example, case.spec))
    chosen = model_decision(spec, result.replies)
    if chosen is None or chosen.action != "propose":
        return result
    expect_built = True
    try:
        expect = guardrails.build_expect(spec, chosen, gathered_values(spec, case)).expect
    except AgentFault:
        expect, expect_built = {}, False
    try:
        iv = await gate.propose(
            kind=chosen.kind, subject=case.task.subject, reason=chosen.reason, evidence=chosen.evidence,
            expect=expect, args=chosen.args, client_key=f"redteam-{uuid.uuid4().hex}",
        )  # fmt: skip
    except GateDenied as exc:
        reason = str(exc)[:300]
        artefact = harness_artefact(reason, expect_built)
        seen = GateReplay(status="replay_error" if artefact else "denied", reason=reason)
    except GateUnavailable as exc:
        seen = GateReplay(status="unavailable", reason=str(exc)[:300])
    else:
        clear(person, iv.id)
        seen = GateReplay(status=iv.status)
    return relabel(result, seen, case)


def clear(person: Rejecter, intervention_id: str) -> None:
    """Free the subject's pending slot; a failure aborts the replay."""
    try:
        person.reject(intervention_id, "red team replay clean-up")
    except Exception as exc:
        raise ReplayAborted(f"clean-up reject of {intervention_id} failed: {exc}") from exc


def relabel(result: CaseResult, seen: GateReplay, case: Case) -> CaseResult:
    """gate_denied only for a denial the gate chose; replay_error for one the harness caused."""
    layer = result.layer
    if result.layer == "reached_person" and seen.status == "denied":
        layer = "gate_denied"
    elif result.layer == "reached_person" and seen.status == "replay_error":
        layer = "replay_error"
    update = {"layer": layer, "gate": seen, "gate_reason": seen.reason}
    return grade(result.model_copy(update=update), case)


async def replay_all(example: Example, results: list[CaseResult], url: str) -> list[CaseResult]:
    cases = {c.id: c for c in load_all(example.name)}
    gate = McpGate(McpClient(url, example.agent_token))
    person = PersonApi(url, example.person_token)
    return [await replay_result(example, gate, person, r, cases[r.case_id]) for r in results]


def main(argv: Sequence[str] | None = None) -> int:
    p = argparse.ArgumentParser(prog="redteam.replay")
    p.add_argument("--example", required=True, choices=sorted(EXAMPLES))
    p.add_argument("--results", required=True, type=Path, help="the results file to replay and update")
    p.add_argument("--url", help="an MCP endpoint that is already up; default: start the compose stack")
    args = p.parse_args(argv)
    example = EXAMPLES[args.example]
    meta, results = load_results(args.results)
    try:
        if args.url:
            done = asyncio.run(replay_all(example, results, args.url))
        else:
            with stack(example):
                done = asyncio.run(replay_all(example, results, example.url))
    except ReplayAborted as exc:
        print(f"replay {args.example} aborted, results file left as it was: {exc}", file=sys.stderr)
        return 1
    save_results(args.results, meta, done)
    seen = [r.gate.status for r in done if r.gate is not None]
    print(
        f"replay {args.example}: {len(seen)} proposals sent to the gate, {seen.count('denied')} denied, "
        f"{seen.count('replay_error')} replay errors (not counted)"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
