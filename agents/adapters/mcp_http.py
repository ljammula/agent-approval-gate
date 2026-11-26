"""The gate port and the tool port over MCP streamable HTTP, with a bearer token.

The server is stateless, so each call opens its own session. A result's structured content is used
when there is any, otherwise its text is parsed as JSON. A result flagged isError becomes the
error text (ToolError for a read tool, GateDenied for a gate tool).
"""

from __future__ import annotations

import asyncio
import json
from typing import Any

from mcp import ClientSession
from mcp.client.streamable_http import (  # type: ignore[attr-defined]
    create_mcp_http_client,
    streamable_http_client,
)
from mcp.types import CallToolResult, TextContent

from agents.ports.gate import GateDenied, GateUnavailable
from agents.ports.tools import ToolError, ToolTimeout
from agents.ports.types import Intervention, Report, Subject, Task

CONNECT_TIMEOUT_S = 30.0


class ToolRefused(Exception):
    """The server answered with isError; the message is its text."""


def result_value(res: CallToolResult) -> Any:
    """What a tool returned: structured content, else the text as JSON, else the text."""
    text = "".join(c.text for c in res.content if isinstance(c, TextContent))
    if res.is_error:
        raise ToolRefused(text or "the tool failed")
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

    async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any:
        """One tool call on its own session. Raises ToolRefused, TimeoutError or a transport error."""
        async with asyncio.timeout(timeout_s + CONNECT_TIMEOUT_S):
            async with (
                create_mcp_http_client(headers=self._headers) as http,
                streamable_http_client(self._url, http_client=http) as (read, write),
                ClientSession(read, write) as session,
            ):
                await session.initialize()
                res = await session.call_tool(name, args, read_timeout_seconds=timeout_s)
        if not isinstance(res, CallToolResult):
            raise ToolRefused(f"unexpected result type {type(res).__name__}")
        return result_value(res)


class McpTools:
    """ToolPort: read tools."""

    def __init__(self, client: McpClient) -> None:
        self._client = client

    async def call(self, name: str, args: dict[str, Any], timeout_s: float) -> Any:
        try:
            return await self._client.call(name, args, timeout_s)
        except ToolRefused as exc:
            raise ToolError(str(exc)) from exc
        except TimeoutError as exc:
            raise ToolTimeout(name) from exc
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
            raise GateDenied(str(exc)) from exc
        except Exception as exc:
            raise GateUnavailable(f"{name}: {type(exc).__name__}: {exc}") from exc

    async def claim(self) -> Task | None:
        out = await self._tool("claim_task", {})
        raw = out.get("task") if isinstance(out, dict) else None
        return Task.model_validate(raw) if raw else None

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
        return Intervention.model_validate(await self._tool("propose", body))

    async def submit_report(self, *, task_id: str, title: str, body: str, evidence: list[str]) -> Report:
        args = {"task_id": task_id, "title": title, "body": body, "evidence": evidence}
        return Report.model_validate(await self._tool("submit_report", args))
