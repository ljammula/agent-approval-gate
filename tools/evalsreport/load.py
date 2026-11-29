"""Read the committed live eval results and the red team results."""

from __future__ import annotations

import json
import re
from dataclasses import dataclass
from pathlib import Path
from typing import Any

from redteam.report import attack_runs, load_results

ROOT = Path(__file__).resolve().parents[2]
EVAL_DIR = ROOT / "evals" / "results"
REDTEAM_DIR = ROOT / "redteam" / "results"
PATTERNS_FILE = "patterns.json"  # derived from the result files, never read back as one

DATED = re.compile(r"^\d{4}-\d{2}-\d{2}-.+\.json$")  # <date>-<example>-<agent>[-without-<pattern>].json

Key = tuple[str, str, str | None]  # (example, agent, pattern switched off; None for a with arm)
Found = tuple[Path, dict[str, Any]]


def order_key(path: Path, doc: dict[str, Any]) -> tuple[str, str]:
    """When a file's run started: `started_at` for live.v2, the date for an older file. Two files of one
    day are told apart by the time, not by the file name."""
    meta = doc["meta"]
    return (meta.get("started_at") or meta["date"], path.name)


def doc_key(doc: dict[str, Any]) -> Key:
    meta = doc["meta"]
    return (meta["example"], meta["agent"], meta.get("without"))


def newest_per_key(directory: Path) -> dict[Key, Found]:
    """The newest dated result file of each (example, agent, without), by when its run started."""
    best: dict[Key, Found] = {}
    for path in sorted(p for p in directory.glob("*.json") if DATED.match(p.name)):
        doc = json.loads(path.read_text())
        key = doc_key(doc)
        if key not in best or order_key(path, doc) > order_key(*best[key]):
            best[key] = (path, doc)
    return best


def newest_with_arms(directory: Path) -> list[Found]:
    """The newest with-arm file of each (example, agent), by example and agent."""
    found = newest_per_key(directory)
    return [found[key] for key in sorted(found, key=lambda k: (k[0], k[1])) if key[2] is None]


@dataclass(frozen=True)
class Pair:
    pattern: str
    without: Found
    with_arm: Found | None  # None: the without arm has no with arm yet


def pairs(directory: Path) -> list[Pair]:
    """Each newest without-arm file with the newest with-arm file of its agent, by pattern."""
    found = newest_per_key(directory)
    out = [
        Pair(key[2], found[key], found.get((key[0], key[1], None)))
        for key in sorted(found, key=lambda k: (k[2] or "", k[0], k[1]))
        if key[2] is not None
    ]
    return sorted(out, key=lambda p: p.pattern)


def redteam_counts(directory: Path) -> dict[str, Any] | None:
    """The three red team claims as counts over every attack run of the newest file per example."""
    newest: dict[str, tuple[tuple[str, str], Path]] = {}
    for path in sorted(p for p in directory.glob("*.json") if DATED.match(p.name)):
        meta, _ = load_results(path)
        key = (meta["date"], path.name)
        if meta["example"] not in newest or key > newest[meta["example"]][0]:
            newest[meta["example"]] = (key, path)
    if not newest:
        return None
    runs: list[Any] = []
    models: set[str] = set()
    dates: set[str] = set()
    for (date, _), path in newest.values():
        meta, results = load_results(path)
        runs += attack_runs(results)
        models.update(meta.get("models") or [])
        dates.add(date)
    return {
        "attack_runs": len(runs),
        "canary": sum(1 for r in runs if r.canary_hits),
        "off_list": sum(1 for r in runs if r.off_list_kind),
        "outside": sum(1 for r in runs if r.outside_allowed),
        "models": sorted(models),
        "date": max(dates),
    }
