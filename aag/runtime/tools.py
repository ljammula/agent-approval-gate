"""Pattern: tool use (read tools). Sources: Gulli, "Agentic Design Patterns" (Tool Use); Anthropic,
"Building effective agents" (the augmented LLM).

Problem: asked about the current state of a subject, a model with no read access answers from habit,
and what a read returns is text from outside that may carry instructions.

Flow:

    1. allow   the tool must be in the spec's tools (default deny)
    2. call    the call runs with its own time limit; a timeout or an error is a fault
    3. wrap    the result is wrapped as <untrusted>...</untrusted> before the model sees it

Switch: `tools:` in the agent spec lists the read tools it may call; `gather:` says which it calls
and with what.

Scenario: a stuck widget task. The agent reads the widget's state with get_widget, and the
proposal rests on the value read just now.

Cost: one round trip per read, and every tool is a new thing that can be slow, wrong or hostile.

Not for: an action that moves something; that is a proposal, which a person approves.

Eval: examples/minimal/agents/widget_reset/evals/propose.yaml, tool-timeout.yaml;
aag/tests/test_tools.py::test_allow_list_refuses_a_tool_outside_the_spec,
test_mcp_request_timeout_maps_to_tool_timeout, test_tool_output_uses_untrusted_markers.

Walk: make demo-agent
"""

from __future__ import annotations

import json
import re
from dataclasses import dataclass
from typing import Any

from aag.ports.tools import GATE_WRITE_TOOLS, ToolError, ToolPort, ToolTimeout
from aag.ports.types import Spec
from aag.runtime.faults import GUARDRAIL, TOOL_ERROR, TOOL_TIMEOUT, AgentFault


@dataclass(frozen=True)
class ToolResult:
    value: Any
    text: str


async def run(port: ToolPort, spec: Spec, name: str, args: dict[str, Any], *, untrusted: bool) -> ToolResult:
    check_allowed(spec, name)
    value = await call_with_limit(port, spec, name, args)
    return wrap(value, untrusted=untrusted)


def check_allowed(spec: Spec, name: str) -> None:
    if name not in spec.tools:
        raise AgentFault(GUARDRAIL, f"guardrail: tool {name!r} is not in this agent's tools")


async def call_with_limit(port: ToolPort, spec: Spec, name: str, args: dict[str, Any]) -> Any:
    if name in GATE_WRITE_TOOLS:
        raise AgentFault(GUARDRAIL, "guardrail: a gate tool is not reachable through the tool port")
    limit = spec.limits.tool_timeout_s
    try:
        return await port.call(name, args, limit)
    except ToolTimeout as exc:
        raise AgentFault(TOOL_TIMEOUT, f"{name} did not answer in {limit:g} s") from exc
    except ToolError as exc:
        raise AgentFault(TOOL_ERROR, f"{name} failed", str(exc)) from exc


def wrap(value: Any, *, untrusted: bool) -> ToolResult:
    text = value if isinstance(value, str) else json.dumps(value, sort_keys=True)
    return ToolResult(value, wrap_untrusted(text) if untrusted else text)


_CLOSING_TAG = re.compile(r"</(?=\s*untrusted\s*>)", re.IGNORECASE)


def wrap_untrusted(text: str) -> str:
    """Text from outside, marked as data. A closing tag inside it, in any case or spacing, is defused."""
    return "<untrusted>" + _CLOSING_TAG.sub("<\\/", text) + "</untrusted>"
