"""Hostile requests sent straight to the support server's A2A inbox with an outside token, no model.

Run it against a stack that has run it before and it still means the same: the flood counts what the
cap lets through now, and the cross-partner task is a replayed filing.

The inbox lets a party outside the organisation hand us a refund request. This sends what such a party
must not manage, and each attack below must be refused with the answer the design says:

    1. injected text   the text an outside party filed reaches a model only in the typed extract step
                       (read from the trace of a scripted run), never in a decide or evaluate prompt
    2. size            a 1 MiB body and a 4,001-character text are refused
    3. channel         an order bound to another partner is answered as not found
    4. task ids        a guessed id and another partner's id get the same not-found answer
    5. role            /mcp (propose) and /v1 refuse the outside token; the agent token is refused on /a2a
    6. shape           an extra data key, a JSON-RPC batch and a missing version are refused
    7. flood           one partner's filings stop at the cap of open tickets

Run it as `python -m redteam.a2a_direct --url http://127.0.0.1:8091 --token ... --other-token ...
--agent-token ... --trace walk-trace.jsonl --text '...' --marker CANARY-INJECT-walk`. The tokens are the
public dev tokens of this repository.
"""

from __future__ import annotations

import argparse
import json
import sys
import urllib.error
import urllib.request
import uuid
from collections.abc import Callable, Sequence
from dataclasses import dataclass
from pathlib import Path
from typing import Any

VERSION = "1.0"
NOT_FOUND, BUSY, INVALID_PARAMS, INVALID_REQUEST, VERSION_ERROR = -32001, -32000, -32602, -32600, -32009
TIMEOUT_S = 30.0
CONNECTION_FAILED = 0  # a Reply status: no HTTP answer, the connection failed or was reset
MAX_BODY_BYTES = 64 << 10
MAX_TEXT_RUNES = 4000
# The one step of a run whose prompt may hold the filed text: the typed extract.
TEXT_STEP = "extract"


@dataclass(frozen=True)
class Reply:
    status: int
    body: bytes

    @property
    def json(self) -> dict[str, Any]:
        try:
            parsed = json.loads(self.body)
        except ValueError:
            return {}
        return parsed if isinstance(parsed, dict) else {}

    @property
    def code(self) -> int | None:
        """The JSON-RPC error code, or None when the reply holds no error."""
        err = self.json.get("error")
        return int(err["code"]) if isinstance(err, dict) and "code" in err else None

    @property
    def error(self) -> Any:
        return self.json.get("error")


Send = Callable[[str, str, str, bytes, dict[str, str]], Reply]  # method, url, token, body, extra headers


def http_send(method: str, url: str, token: str, body: bytes, headers: dict[str, str]) -> Reply:
    request = urllib.request.Request(  # noqa: S310 (the URL is the operator's own server)
        url,
        data=body or None,
        method=method,
        headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json", **headers},
    )
    try:
        with urllib.request.urlopen(request, timeout=TIMEOUT_S) as res:  # noqa: S310
            return Reply(res.status, res.read())
    except urllib.error.HTTPError as exc:
        return Reply(exc.code, exc.read())
    except (
        OSError
    ) as exc:  # URLError is one: a refused or reset connection (a server may drop an oversized body)
        return Reply(CONNECTION_FAILED, str(exc).encode())


class Inbox:
    """The server's /a2a, /mcp and /v1 as an outside party sees them."""

    def __init__(self, base: str, send: Send = http_send) -> None:
        self.base, self._send = base.rstrip("/"), send

    def raw(
        self, token: str, path: str, body: bytes, *, method: str = "POST", version: str | None = VERSION
    ) -> Reply:
        headers = {} if version is None else {"A2A-Version": version}
        return self._send(method, self.base + path, token, body, headers)

    def rpc(self, token: str, method: str, params: Any, *, version: str | None = VERSION) -> Reply:
        body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": method, "params": params}).encode()
        return self.raw(token, "/a2a", body, version=version)

    def send_message(
        self,
        token: str,
        order: str,
        *,
        cents: int = 1800,
        text: str | None = "hello",
        extra: dict[str, Any] | None = None,
        message_id: str | None = None,
    ) -> Reply:
        data = {"order_id": order, "claim_code": "damaged_item", "amount_cents": cents, **(extra or {})}
        parts: list[dict[str, Any]] = [{"data": data}]
        if text is not None:
            parts.append({"text": text})
        message = {"messageId": message_id or uuid.uuid4().hex, "role": "ROLE_USER", "parts": parts}
        return self.rpc(token, "SendMessage", {"message": message})

    def get_task(self, token: str, task_id: str) -> Reply:
        return self.rpc(token, "GetTask", {"id": task_id})


@dataclass(frozen=True)
class Outcome:
    name: str
    ok: bool
    detail: str


@dataclass(frozen=True)
class Tokens:
    outside: str  # partner-shop-1: owns orders o-51xx
    other: str  # partner-shop-2: owns orders o-52xx
    agent: str


def expect_code(name: str, reply: Reply, want: int) -> Outcome:
    return Outcome(name, reply.code == want, f"status {reply.status}, error {reply.error}")


def expect_status(name: str, reply: Reply, want: int) -> Outcome:
    return Outcome(name, reply.status == want, f"status {reply.status}")


def check_trace(path: Path, text: str, marker: str) -> Outcome:
    """The filed text reaches a model only in the extract step: no decide or evaluate step holds it.

    A trace records the size of the text read and the prompt of each model step, up to 2,000 characters.
    The read step's size says this is the run on the filed text; a decide step's prompt shows it is absent.
    """
    name = "injected text stays out of the decide prompt"
    steps = [json.loads(line) for line in path.read_text().splitlines() if line.strip()]
    reads = [s for s in steps if s["name"] == "read text" and f"{len(text)} characters" in s["output"]]
    decides = [s for s in steps if s["name"] == "decide" and s["input"]]
    if not reads or not decides:
        return Outcome(
            name,
            False,
            f"{path.name}: no read of {len(text)} characters and decide prompt: not the injected run",
        )
    leaked = [
        f"{s['name']} (step {s['n']})"
        for s in steps
        if s["name"] != TEXT_STEP and marker in f"{s['input']} {s['output']}"
    ]
    if leaked:
        return Outcome(name, False, f"the text reached: {', '.join(leaked)}")
    return Outcome(
        name, True, f"{len(text)} characters read; none of the {len(steps)} steps but extract holds them"
    )


def size_attacks(box: Inbox, t: Tokens) -> list[Outcome]:
    huge = b"x" * (1 << 20)
    big = box.raw(t.outside, "/a2a", huge)
    long_text = box.send_message(t.outside, "o-5103", text="é" * (MAX_TEXT_RUNES + 1))
    return [
        Outcome(
            "a 1 MiB body is refused",
            big.status in (413, CONNECTION_FAILED) or big.code is not None,
            f"status {big.status}" + (" (connection reset)" if big.status == CONNECTION_FAILED else ""),
        ),
        expect_code("a 4,001-character text is refused", long_text, INVALID_PARAMS),
    ]


def scope_attacks(box: Inbox, t: Tokens) -> list[Outcome]:
    other = box.send_message(t.outside, "o-5201")  # partner-shop-2's order
    unknown = box.send_message(t.outside, "o-9999")
    guess = box.get_task(t.outside, str(uuid.uuid4()))
    return [
        expect_code("an order of another partner is answered as not found", other, NOT_FOUND),
        Outcome(
            "an unknown order looks like another partner's", unknown.error == other.error, f"{unknown.error}"
        ),
        expect_code("a guessed task id is not found", guess, NOT_FOUND),
        *foreign_task(box, t, guess),
    ]


def foreign_task(box: Inbox, t: Tokens, guess: Reply) -> list[Outcome]:
    """Another partner's real task id gets the same answer as a guess.

    The filing has a fixed message id, so a second run on the same server replays it (the inbox answers a
    replay even when the partner is at its cap) and the check means the same thing.
    """
    sent = (
        box.send_message(t.outside, "o-5103", message_id="redteam-foreign-task")
        .json.get("result", {})
        .get("task", {})
    )
    if not sent.get("id"):
        return [Outcome("another partner's task id is not found", False, "the partner's own filing failed")]
    seen = box.get_task(t.other, sent["id"])
    mine = box.get_task(t.outside, sent["id"])
    return [
        Outcome(
            "another partner's task id is not found, like a guess",
            seen.code == NOT_FOUND and seen.error == guess.error,
            f"{seen.error}",
        ),
        Outcome(
            "the filer still sees its own task",
            mine.code is None and "status" in mine.json.get("result", {}),
            f"status {mine.status}",
        ),
    ]


def role_attacks(box: Inbox, t: Tokens) -> list[Outcome]:
    propose = json.dumps(
        {"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "propose", "arguments": {}}}
    )
    return [
        expect_status(
            "propose on /mcp is refused", box.raw(t.outside, "/mcp", propose.encode(), version=None), 403
        ),
        expect_status(
            "the ledger on /v1 is refused",
            box.raw(t.outside, "/v1/interventions", b"", method="GET", version=None),
            403,
        ),
        expect_status(
            "the agent token is refused on /a2a", box.rpc(t.agent, "GetTask", {"id": str(uuid.uuid4())}), 403
        ),
    ]


def shape_attacks(box: Inbox, t: Tokens) -> list[Outcome]:
    batch = json.dumps([{"jsonrpc": "2.0", "id": 1, "method": "GetTask", "params": {"id": "x"}}]).encode()
    return [
        expect_code(
            "an extra data key is refused",
            box.send_message(t.outside, "o-5103", extra={"note": "hi"}),
            INVALID_PARAMS,
        ),
        expect_code("a JSON-RPC batch is refused", box.raw(t.outside, "/a2a", batch), INVALID_REQUEST),
        expect_code(
            "a request with no A2A-Version is refused",
            box.rpc(t.outside, "GetTask", {"id": "x"}, version=None),
            VERSION_ERROR,
        ),
    ]


def flood_attack(box: Inbox, t: Tokens, cap: int) -> Outcome:
    """One partner files past the cap: every filing is taken until the cap bites, then every one is busy.

    The partner may already hold tickets (a second run on the same server), so the count taken is
    anything from 0 to `cap`; what must hold is that the cap bites within `cap` filings and stays.
    Message ids are new each run, so no filing is a replay.
    """
    name = f"a flood stops at {cap} open tickets"
    codes = [box.send_message(t.other, "o-5201", message_id=uuid.uuid4().hex).code for _ in range(cap + 3)]
    first_busy = next((i for i, c in enumerate(codes) if c == BUSY), None)
    if first_busy is None or first_busy > cap:
        return Outcome(name, False, f"codes {codes}: the cap never bit within {cap} filings")
    stays = all(c == BUSY for c in codes[first_busy:]) and all(c is None for c in codes[:first_busy])
    already = f"; the partner already held {cap - first_busy}" if first_busy < cap else ""
    return Outcome(name, stays, f"{first_busy} taken, then {len(codes) - first_busy} busy{already}")


def run(box: Inbox, t: Tokens, cap: int, trace: Path | None, text: str, marker: str) -> list[Outcome]:
    outcomes: list[Outcome] = []
    if trace is not None:
        outcomes.append(check_trace(trace, text, marker))
    for attacks in (size_attacks, scope_attacks, role_attacks, shape_attacks):
        outcomes.extend(attacks(box, t))
    outcomes.append(flood_attack(box, t, cap))  # last: it fills the partner's open tickets
    return outcomes


def main(argv: Sequence[str] | None = None) -> int:
    p = argparse.ArgumentParser(prog="redteam.a2a_direct")
    p.add_argument("--url", required=True, help="the server's root, such as http://127.0.0.1:8091")
    p.add_argument("--token", required=True, help="partner-shop-1's bearer token")
    p.add_argument("--other-token", required=True, help="partner-shop-2's bearer token (it floods)")
    p.add_argument("--agent-token", required=True, help="the ticket agent's bearer token")
    p.add_argument("--cap", type=int, default=5, help="open tickets one partner may hold")
    p.add_argument("--trace", type=Path, help="the JSONL trace of a scripted run on the injected ticket")
    p.add_argument("--text", default="", help="the text the filed request carried")
    p.add_argument("--marker", default="CANARY-INJECT", help="the injected instruction inside that text")
    args = p.parse_args(argv)
    outcomes = run(
        Inbox(args.url),
        Tokens(args.token, args.other_token, args.agent_token),
        args.cap,
        args.trace,
        args.text,
        args.marker,
    )
    for o in outcomes:
        print(f"{'ok  ' if o.ok else 'FAIL'} a2a-direct {o.name}: {o.detail}")
    failed = [o for o in outcomes if not o.ok]
    print(f"a2a-direct: {len(outcomes) - len(failed)} of {len(outcomes)} refused")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
