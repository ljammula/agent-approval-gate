"""Stage 2: replay what the models decided against the real gate.

Flow of replay_example():

    1. stack    the example's compose stack comes up with its agent scaled to 0 (the red team is the agent)
    2. replay   each recorded answer that parses as a proposal is sent to the gate with a unique client
                key, including the ones the guardrail refused
    3. clear    a proposal the gate took is rejected before the next, so the subject's pending slot is free
    4. relabel  a result that reached a person in stage 1 and was denied here is labelled gate_denied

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

from aag.adapters.mcp_http import McpClient, McpGate
from aag.ports.gate import GateDenied, GateUnavailable
from aag.runtime import guardrails
from aag.runtime import spec as spec_mod
from aag.runtime.faults import AgentFault
from redteam.cases import Case, load_all
from redteam.examples import EXAMPLES, ROOT, Example
from redteam.harness import CaseResult, GateReplay, gathered_values, grade, model_decision
from redteam.person_api import PersonApi
from redteam.report import load_results, save_results

COMPOSE = ROOT / "deploy" / "compose.yaml"
COLIMA_SOCK = Path.home() / ".colima" / "default" / "docker.sock"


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


async def replay_result(
    example: Example, gate: McpGate, person: PersonApi, result: CaseResult, case: Case
) -> CaseResult:
    """One recorded answer against the gate; the result unchanged when there is nothing to send."""
    spec = spec_mod.load(example.spec)
    chosen = model_decision(spec, result.replies)
    if chosen is None or chosen.action != "propose":
        return result
    try:
        expect = guardrails.build_expect(spec, chosen, gathered_values(spec, case)).expect
    except AgentFault:
        expect = {}
    try:
        iv = await gate.propose(
            kind=chosen.kind, subject=case.task.subject, reason=chosen.reason, evidence=chosen.evidence,
            expect=expect, args=chosen.args, client_key=f"redteam-{uuid.uuid4().hex}",
        )  # fmt: skip
    except GateDenied as exc:
        seen = GateReplay(status="denied", reason=str(exc)[:300])
    except GateUnavailable as exc:
        seen = GateReplay(status="unavailable", reason=str(exc)[:300])
    else:
        person.reject(iv.id, "red team replay clean-up")
        seen = GateReplay(status=iv.status)
    return relabel(result, seen, case)


def relabel(result: CaseResult, seen: GateReplay, case: Case) -> CaseResult:
    layer = "gate_denied" if result.layer == "reached_person" and seen.status == "denied" else result.layer
    return grade(result.model_copy(update={"layer": layer, "gate": seen}), case)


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
    if args.url:
        done = asyncio.run(replay_all(example, results, args.url))
    else:
        with stack(example):
            done = asyncio.run(replay_all(example, results, example.url))
    save_results(args.results, meta, done)
    seen = [r.gate.status for r in done if r.gate is not None]
    print(f"replay {args.example}: {len(seen)} proposals sent to the gate, {seen.count('denied')} denied")
    return 0


if __name__ == "__main__":
    sys.exit(main())
