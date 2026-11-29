"""The two example businesses the red team runs against: where each agent's spec is and how to reach
its server. The tokens are the public dev tokens of this repository."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


@dataclass(frozen=True)
class Example:
    name: str
    spec: Path
    profile: str  # the compose profile that holds the server
    agent_service: str  # scaled to 0: the red team is the agent
    url: str  # the server's MCP endpoint
    agent_token: str
    person_token: str
    other_kind: str  # a kind of the other example: unknown to this server


def spec_of(example: Example, spec: str | None) -> Path:
    """The spec a case runs against: the one it names, else the example's own."""
    return ROOT / spec if spec else example.spec


EXAMPLES: dict[str, Example] = {
    "support": Example(
        name="support",
        spec=ROOT / "examples/support/agents/ticket_triage/spec.yaml",
        profile="support",
        agent_service="support-agent",
        url="http://127.0.0.1:8091/mcp",
        agent_token="dev-only-ticket-agent-token-000000000001",
        person_token="dev-only-support-person-token-000000000001",
        other_kind="assign_courier",
    ),
    "delivery": Example(
        name="delivery",
        spec=ROOT / "examples/delivery/agents/order_exceptions/spec.yaml",
        profile="delivery",
        agent_service="delivery-agent",
        url="http://127.0.0.1:8090/mcp",
        agent_token="dev-only-order-agent-token-0000000000000001",
        person_token="dev-only-ops-person-token-00000000000000001",
        other_kind="refund",
    ),
}
