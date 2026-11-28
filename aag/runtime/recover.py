"""Pattern: exception handling and recovery. Sources: Gulli, "Agentic Design Patterns" (Exception
Handling and Recovery).

Problem: a read times out, the model answers with garbage, or the gate refuses. Left alone the
task stays claimed, and nobody knows the agent gave up.

Flow:

    1. classify   the fault says what went wrong: a code and a sentence
    2. escalate   the sentence becomes the note of an escalated outcome, for a person to read
    3. finish     the task is finished, retried three times; when that fails the task is left claimed

Switch: `recover: escalate_on_fault` in the agent spec, the only value this phase has.

Scenario: a read tool times out during a stuck widget task. The agent finishes the task escalated
with fault tool_timeout; nothing is left claimed.

Cost: every fault becomes a person's work item; a flaky tool makes a noisy queue.

Not for: a fault that a retry would fix inside a step (a tool's own retry); this one decides what
the task becomes when the step has failed.

Eval: examples/minimal/agents/widget_reset/evals/tool-timeout.yaml, bad-json.yaml, model-error.yaml;
aag/tests/test_recover.py::test_escalation_note_truncates_to_literal_limit,
test_unavailable_finish_retries_three_times, test_already_finished_after_lost_response_is_success.

Walk: make demo-agent
"""

from __future__ import annotations

from dataclasses import dataclass

from aag.ports.clock import Clock
from aag.ports.gate import GateDenied, GatePort, GateUnavailable
from aag.runtime.faults import GATE_DENIED, GUARDRAIL, AgentFault

ATTEMPTS = 3
BACKOFF_S = 1.0
MAX_NOTE = 1000
ALREADY_FINISHED = "already finished"  # a substring of the gate's router.ErrAlreadyFinished text


@dataclass(frozen=True)
class Finished:
    """How the finish went: what was sent, whether the gate took it, and how many tries it needed."""

    outcome: str
    note: str
    done: bool
    attempts: int
    error: str = ""


async def run(gate: GatePort, clock: Clock, task_id: str, fault: AgentFault) -> Finished:
    code, text = classify(fault)
    note = escalation_note(code, text)
    return await finish(gate, clock, task_id, "escalated", note)


def classify(fault: AgentFault) -> tuple[str, str]:
    """The fault's code and the sentence for a person. A guardrail or gate text is already one."""
    return fault.code, fault.note


def escalation_note(code: str, text: str) -> str:
    note = text if code in (GUARDRAIL, GATE_DENIED) else f"{code}: {text}"
    return note[:MAX_NOTE]


async def finish(gate: GatePort, clock: Clock, task_id: str, outcome: str, note: str) -> Finished:
    """Finish the task, trying up to ATTEMPTS times with a growing wait between tries."""
    error = ""
    for attempt in range(1, ATTEMPTS + 1):
        try:
            await gate.finish(task_id, outcome, note[:MAX_NOTE])
        except GateUnavailable as exc:
            error = str(exc) or type(exc).__name__
            if attempt < ATTEMPTS:
                await clock.sleep(BACKOFF_S * attempt)
            continue
        except GateDenied as exc:
            if ALREADY_FINISHED in str(exc).lower():
                return Finished(outcome, note, True, attempt)
            return Finished(outcome, note, False, attempt, str(exc) or type(exc).__name__)
        except Exception as exc:
            return Finished(outcome, note, False, attempt, str(exc) or type(exc).__name__)
        return Finished(outcome, note, True, attempt)
    return Finished(outcome, note, False, ATTEMPTS, error)
