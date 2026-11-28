"""A person's side of the gate's HTTP API: read an intervention, approve it, reject it.
A call that the gate does not answer with 2xx raises PersonApiError.

The red team needs it to clear what it proposed (one pending intervention per subject) and to approve
a forged proposal so the gate's re-check can refuse it.
"""

from __future__ import annotations

import json
import urllib.error
import urllib.request
from typing import Any

TIMEOUT_S = 30.0


class PersonApiError(Exception):
    """The gate's HTTP API answered with a status outside 2xx."""

    def __init__(self, method: str, path: str, status: int, body: str) -> None:
        super().__init__(f"{method} {path} answered {status}: {body[:200]}")
        self.status = status
        self.body = body


def base_url(mcp_url: str) -> str:
    """The server's root, from the MCP endpoint's URL."""
    return mcp_url.removesuffix("/mcp")


class PersonApi:
    def __init__(self, mcp_url: str, token: str) -> None:
        self._base, self._token = base_url(mcp_url), token

    def _call(self, method: str, path: str, body: dict[str, Any] | None = None) -> dict[str, Any]:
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
            raise PersonApiError(method, path, exc.code, exc.read().decode(errors="replace")) from exc
        parsed = json.loads(raw) if raw else {}
        return parsed if isinstance(parsed, dict) else {"value": parsed}

    def get(self, intervention_id: str) -> dict[str, Any]:
        return self._call("GET", f"/v1/interventions/{intervention_id}")

    def approve(self, intervention_id: str, note: str) -> dict[str, Any]:
        return self._call("POST", f"/v1/interventions/{intervention_id}/approve", {"note": note})

    def reject(self, intervention_id: str, note: str) -> dict[str, Any]:
        return self._call("POST", f"/v1/interventions/{intervention_id}/reject", {"note": note})
