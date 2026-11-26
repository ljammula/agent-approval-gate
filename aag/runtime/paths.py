"""Dotted paths into nested data: `widget.state` in `{"widget": {"state": "on"}}`."""

from __future__ import annotations

import json
from typing import Any


def lookup(data: Any, path: str) -> Any:
    """The value at `path`, or KeyError naming the part that is missing."""
    cur = data
    for part in path.split("."):
        if isinstance(cur, dict) and part in cur:
            cur = cur[part]
        else:
            raise KeyError(part)
    return cur


def as_text(value: Any) -> str:
    """A value as the string the gate stores in an expectation."""
    return value if isinstance(value, str) else json.dumps(value, sort_keys=True)
