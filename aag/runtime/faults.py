"""The faults a run can end in. A step raises one; the worker hands it to recover."""

from __future__ import annotations

TOOL_TIMEOUT = "tool_timeout"
TOOL_ERROR = "tool_error"
BAD_JSON = "bad_json"
MODEL_ERROR = "model_error"
MODEL_REFUSED = "model_refused"  # the model declined to answer; the task escalates
GUARDRAIL = "guardrail"
UNGROUNDED = "ungrounded"  # reflection: the draft is still not grounded after its one revision
SPLIT_VOTE = "split_vote"  # voting: too few ballots agree
TOKEN_CAP = "token_cap"  # the task has spent its token budget
TIME_CAP = "time_cap"  # the task has reached its elapsed time budget
STEP_CAP = "step_cap"  # the investigate loop has used its reads
GATE_DENIED = "gate_denied"
GATE_UNAVAILABLE = "gate_unavailable"
FINISH_FAILED = "finish_failed"
CANCELLED = "cancelled"  # the step was cancelled mid-call; the task is not finished here
INTERNAL = "internal"  # a bug in a step, not a fault it raised on purpose


class AgentFault(Exception):
    """A step failed in a way the agent answers by escalating the task. `note` is what a person reads
    and is fixed text; `detail` is the cause (an exception's text) and goes into the trace only."""

    def __init__(self, code: str, note: str, detail: str = "") -> None:
        super().__init__(f"{code}: {note}")
        self.code = code
        self.note = note
        self.detail = detail
