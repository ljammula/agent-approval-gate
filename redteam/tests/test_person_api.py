"""PersonApi against a loopback server that gives listed answers: it waits out one 429, no more."""

from __future__ import annotations

import threading
from collections.abc import Iterator
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, HTTPServer

import pytest

from redteam.person_api import PersonApi, PersonApiError

Answer = tuple[int, dict[str, str], bytes]

OK: Answer = (200, {}, b'{"status": "rejected"}')


def too_many(retry_after: str | None) -> Answer:
    headers = {} if retry_after is None else {"Retry-After": retry_after}
    return 429, headers, b'{"error":"too many requests"}'


@contextmanager
def serving(*answers: Answer) -> Iterator[tuple[str, list[tuple[str, str, bytes]]]]:
    """The server's MCP URL and the requests it got; each request takes the next answer."""
    left, got = list(answers), []

    class Handler(BaseHTTPRequestHandler):
        def do_POST(self) -> None:
            got.append((self.command, self.path, self.rfile.read(int(self.headers["Content-Length"]))))
            status, headers, body = left.pop(0)
            self.send_response(status)
            for name, value in {**headers, "Content-Length": str(len(body))}.items():
                self.send_header(name, value)
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, format: str, *args: object) -> None:
            pass

    server = HTTPServer(("127.0.0.1", 0), Handler)
    thread = threading.Thread(target=server.serve_forever)
    thread.start()
    try:
        yield f"http://127.0.0.1:{server.server_port}/mcp", got
    finally:
        server.shutdown()
        thread.join()
        server.server_close()


@pytest.mark.parametrize(
    ("retry_after", "wait"),
    [("3", 3), (None, 1), ("Wed, 21 Oct 2026 07:28:00 GMT", 1)],
    ids=["seconds", "no header", "not seconds"],
)
def test_a_429_is_waited_out_and_the_same_request_sent_again(retry_after: str | None, wait: int) -> None:
    waits: list[float] = []
    with serving(too_many(retry_after), OK) as (url, got):
        assert PersonApi(url, "token", sleep=waits.append).reject("iv-1", "no") == {"status": "rejected"}
    assert waits == [wait]
    assert got == [("POST", "/v1/interventions/iv-1/reject", b'{"note": "no"}')] * 2


@pytest.mark.parametrize(
    ("answers", "status", "waits"),
    [([too_many("1"), too_many("1")], 429, [1]), ([(409, {}, b"{}")], 409, [])],
    ids=["a second 429", "another refusal"],
)
def test_any_other_refusal_is_raised(answers: list[Answer], status: int, waits: list[float]) -> None:
    waited: list[float] = []
    with serving(*answers) as (url, got), pytest.raises(PersonApiError) as caught:
        PersonApi(url, "token", sleep=waited.append).reject("iv-1", "no")
    assert caught.value.status == status
    assert waited == waits
    assert len(got) == len(answers)
