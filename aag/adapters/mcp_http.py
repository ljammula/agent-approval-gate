"""The gate port and the tool port over MCP streamable HTTP, with a bearer token.

The server is stateless, so each call opens its own session. A result's structured content is used
when there is any, otherwise its text is parsed as JSON. A result flagged isError becomes the
error text (ToolError for a read tool). For a gate tool the server tells a refusal from a failure:
a refusal (isError, the table's text) is GateDenied and is never retried; a failure (isError with
_meta["aag/error"] == "failure", text "internal") is GateUnavailable, which the runtime retries. The
server's text is never read to tell them apart, and a failure's text never leaves this module.
"""

from __future__ import annotations

import asyncio
import json
import logging
from typing import Any

from mcp import ClientSession, MCPError
from mcp.client.streamable_http import (  # type: ignore[attr-defined]
    create_mcp_http_client,
    streamable_http_client,
)
from mcp.types import REQUEST_TIMEOUT, CallToolResult, TextContent
from pydantic import ValidationError

from aag.ports.gate import GateDenied, GateUnavailable
from aag.ports.tools import GATE_WRITE_TOOLS, ToolError, ToolTimeout
from aag.ports.types import Intervention, Report, Subject, Task
from aag.runtime.trace import CURRENT_SPAN

CONNECT_TIMEOUT_S = 30.0
log = logging.getLogger("aag.mcp")


# The wire marker of a failure; the same strings as errorMetaKey and failureKind in
# core/api/mcpapi/server.go. core/api/mcpapi/testdata/tool_errors.json pins both sides.
ERROR_META_KEY = "aag/error"
FAILURE = "failure"


class ToolRefused(Exception):
    """The server answered with isError; the message is its text. failure is set when the server
    marked the error as its own failure rather than a refusal."""

    def __init__(self, message: str, *, failure: bool = False) -> None:
        super().__init__(message)
        self.failure = failure


def result_value(res: CallToolResult) -> Any:
    """What a tool returned: structured content, else the text as JSON, else the text."""
    text = "".join(c.text for c in res.content if isinstance(c, TextContent))
    if res.is_error:
        raise ToolRefused(text or "the tool failed", failure=(res.meta or {}).get(ERROR_META_KEY) == FAILURE)
    if res.structured_content is not None:
        return res.structured_content
    try:
        return json.loads(text)
    except json.JSONDecodeError:
        return text


class McpClient:
    def __init__(self, url: str, token: str) -> None:
        self._url = url
        self._headers = {"Authorization": f"Bearer {token}"}

    def call_headers(self) -> dict[str, str]:
        """The headers of one call: the token, and the running step as the caller's W3C trace context."""
        headers = dict(self._headers)
        current = CURRENT_SPAN.get()
        if current is not None:
            headers["traceparent"] = f"00-{current[0]}-{current[1]}-01"
        return headers

    async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any:
        """One tool call on its own session. Raises ToolRefused, TimeoutError or a transport error."""
        async with asyncio.timeout(timeout_s + CONNECT_TIMEOUT_S):
            async with (
                create_mcp_http_client(headers=self.call_headers()) as http,
                streamable_http_client(self._url, http_client=http) as (read, write),
                ClientSession(read, write) as session,
            ):
                await session.initialize()
                res = await session.call_tool(name, args, read_timeout_seconds=timeout_s)
        if not isinstance(res, CallToolResult):
            raise ToolRefused(f"unexpected result type {type(res).__name__}")
        return result_value(res)


class McpTools:
    """ToolPort: read tools. A gate tool is refused here, before any network call."""

    def __init__(self, client: McpClient) -> None:
        self._client = client

    async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any:
        if name in GATE_WRITE_TOOLS:
            raise ToolError(f"{name!r} is a gate tool; it is not reachable through the tool port")
        try:
            return await self._client.call(name, args, timeout_s)
        except ToolRefused as exc:
            raise ToolError(str(exc)) from exc
        except TimeoutError as exc:
            raise ToolTimeout(name) from exc
        except MCPError as exc:
            if exc.code == REQUEST_TIMEOUT:
                raise ToolTimeout(name) from exc
            raise ToolError(f"{type(exc).__name__}: {exc}") from exc
        except Exception as exc:  # a transport failure reads the same to the caller: the tool failed
            raise ToolError(f"{type(exc).__name__}: {exc}") from exc


class McpGate:
    """GatePort: the core tools claim_task, finish_task, propose and submit_report."""

    def __init__(self, client: McpClient, timeout_s: float = 30.0) -> None:
        self._client, self._timeout = client, timeout_s

    async def _tool(self, name: str, args: dict[str, Any]) -> Any:
        try:
            return await self._client.call(name, args, self._timeout)
        except ToolRefused as exc:
            if exc.failure:
                raise GateUnavailable(f"{name}: the gate reported a failure") from exc
            raise GateDenied(str(exc)) from exc
        except TimeoutError as exc:
            raise GateUnavailable(f"{name}: {exc}") from exc
        except MCPError as exc:
            raise GateUnavailable(f"{name}: {exc}") from exc
        except Exception as exc:
            raise GateUnavailable(f"{name}: {type(exc).__name__}: {exc}") from exc

    async def claim(self) -> Task | None:
        out = await self._tool("claim_task", {})
        try:
            if not isinstance(out, dict) or "task" not in out:
                raise ValueError("expected an object with a task field")
            raw = out["task"]
            return Task.model_validate(raw) if raw is not None else None
        except (ValidationError, TypeError, ValueError, AttributeError) as exc:
            raise _bad_response("claim_task", exc) from exc

    async def finish(self, task_id: str, outcome: str, note: str) -> None:
        await self._tool("finish_task", {"task_id": task_id, "outcome": outcome, "note": note})

    async def propose(
        self,
        *,
        kind: str,
        subject: Subject,
        reason: str,
        evidence: list[str],
        expect: dict[str, str],
        args: dict[str, Any],
        client_key: str,
    ) -> Intervention:
        body = {"kind": kind, "subject": subject.model_dump(), "reason": reason, "evidence": evidence,
                "expect": expect, "args": args, "client_key": client_key}  # fmt: skip
        raw = await self._tool("propose", body)
        try:
            intervention = Intervention.model_validate(raw)
        except (ValidationError, TypeError, ValueError, AttributeError) as exc:
            raise _bad_response("propose", exc) from exc
        if intervention.status == "denied":
            outcome = raw.get("outcome") if isinstance(raw, dict) else None
            raise GateDenied(str(outcome) if outcome else "proposal denied")
        return intervention

    async def submit_report(self, *, task_id: str, title: str, body: str, evidence: list[str]) -> Report:
        args = {"task_id": task_id, "title": title, "body": body, "evidence": evidence}
        raw = await self._tool("submit_report", args)
        try:
            return Report.model_validate(raw)
        except (ValidationError, TypeError, ValueError, AttributeError) as exc:
            raise _bad_response("submit_report", exc) from exc


def _bad_response(tool: str, exc: Exception) -> GateUnavailable:
    message = f"bad response from {tool}: {exc}"
    log.warning(message)
    return GateUnavailable(message)
