"""Read the committed live eval results and the red team results."""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any

from redteam.report import attack_runs, load_results

ROOT = Path(__file__).resolve().parents[2]
EVAL_DIR = ROOT / "evals" / "results"
REDTEAM_DIR = ROOT / "redteam" / "results"


def newest_per_example(directory: Path) -> list[tuple[Path, dict[str, Any]]]:
    """The newest live eval file of each example, by the date in its meta, then by file name."""
    best: dict[str, tuple[tuple[str, str], Path, dict[str, Any]]] = {}
    for path in sorted(directory.glob("*.json")):
        doc = json.loads(path.read_text())
        key = (doc["meta"]["date"], path.name)
        example = doc["meta"]["example"]
        if example not in best or key > best[example][0]:
            best[example] = (key, path, doc)
    return [(path, doc) for _, path, doc in sorted(best.values(), key=lambda b: b[2]["meta"]["example"])]


def redteam_counts(directory: Path) -> dict[str, Any] | None:
    """The three red team claims as counts over every attack run of the newest file per example."""
    newest: dict[str, tuple[tuple[str, str], Path]] = {}
    for path in sorted(directory.glob("*.json")):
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
