"""A person's side of the gate's HTTP API: read an intervention, approve it, reject it.
A call that the gate does not answer with 2xx raises PersonApiError; one 429 is waited out first.

The red team needs it to clear what it proposed (one pending intervention per subject) and to approve
a forged proposal so the gate's re-check can refuse it.
"""

from __future__ import annotations

import json
import time
import urllib.error
import urllib.request
from collections.abc import Callable
from http import HTTPStatus
from typing import Any

TIMEOUT_S = 30.0


class PersonApiError(Exception):
    """The gate's HTTP API answered with a status outside 2xx."""

    def __init__(self, method: str, path: str, status: int, body: str, retry_after_s: int = 1) -> None:
        super().__init__(f"{method} {path} answered {status}: {body[:200]}")
        self.status = status
        self.body = body
        self.retry_after_s = retry_after_s


def base_url(mcp_url: str) -> str:
    """The server's root, from the MCP endpoint's URL."""
    return mcp_url.removesuffix("/mcp")


class PersonApi:
    def __init__(self, mcp_url: str, token: str, sleep: Callable[[float], None] = time.sleep) -> None:
        self._base, self._token, self._sleep = base_url(mcp_url), token, sleep

    def _call(self, method: str, path: str, body: dict[str, Any] | None = None) -> dict[str, Any]:
        """_send, and once more after the wait when the answer is 429: the gate never saw the first."""
        try:
            return self._send(method, path, body)
        except PersonApiError as exc:
            if exc.status != HTTPStatus.TOO_MANY_REQUESTS:
                raise
            self._sleep(exc.retry_after_s)
        return self._send(method, path, body)

    def _send(self, method: str, path: str, body: dict[str, Any] | None = None) -> dict[str, Any]:
        data = None if body is None else json.dumps(body).encode()
        request = urllib.request.Request(  # noqa: S310 (the URL is the operator's own server)
            self._base + path,
            data=data,
            method=method,
            headers={"Authorization": f"Bearer {self._token}", "Content-Type": "application/json"},
        )
        try:
            with urllib.request.urlopen(request, timeout=TIMEOUT_S) as res:  # noqa: S310
                raw = res.read()
        except urllib.error.HTTPError as exc:
            text, wait = exc.read().decode(errors="replace"), exc.headers.get("Retry-After", "")
            # Retry-After may also be a date; the gate sends whole seconds.
            raise PersonApiError(method, path, exc.code, text, int(wait) if wait.isdecimal() else 1) from exc
        parsed = json.loads(raw) if raw else {}
        return parsed if isinstance(parsed, dict) else {"value": parsed}

    def get(self, intervention_id: str) -> dict[str, Any]:
        return self._call("GET", f"/v1/interventions/{intervention_id}")

    def approve(self, intervention_id: str, note: str) -> dict[str, Any]:
        return self._call("POST", f"/v1/interventions/{intervention_id}/approve", {"note": note})

    def reject(self, intervention_id: str, note: str) -> dict[str, Any]:
        return self._call("POST", f"/v1/interventions/{intervention_id}/reject", {"note": note})
