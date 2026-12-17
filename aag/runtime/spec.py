"""Load an agent spec from YAML and refuse one that cannot work, naming the field."""

from __future__ import annotations

import re
from collections.abc import Iterator
from pathlib import Path
from typing import Any

import yaml
from pydantic import ValidationError

from aag.ports.tools import GATE_WRITE_TOOLS
from aag.ports.types import Spec
from aag.runtime import figures as figures_mod
from aag.runtime.memory import LABEL as MEMORY_LABEL
from aag.runtime.paths import lookup

# What a gather argument may read from the task: `task.<path>`.
TASK_ROOTS = ("kind", "subject.kind", "subject.id", "payload", "priority")
TASK_PREFIX = "task."


class SpecError(Exception):
    """The spec is not usable; `field` says where."""

    def __init__(self, field: str, message: str) -> None:
        super().__init__(f"{field}: {message}")
        self.field = field


def _read_spec(path: Path) -> Spec | list[SpecError]:
    try:
        raw = yaml.safe_load(path.read_text())
    except (OSError, yaml.YAMLError) as exc:
        raise SpecError("file", f"cannot read {path}: {exc}") from exc
    if not isinstance(raw, dict):
        raise SpecError("file", "the spec must be a YAML mapping")
    try:
        return Spec.model_validate(raw)
    except ValidationError as exc:
        return [SpecError(".".join(str(p) for p in err["loc"]) or "spec", err["msg"]) for err in exc.errors()]


def load(path: Path) -> Spec:
    spec = _read_spec(path)
    if isinstance(spec, list):
        raise spec[0]
    spec = spec.model_copy(update={"playbook_text": _read_playbooks(spec, path.parent)})
    check(spec)
    return spec


def diagnose(path: Path) -> str | list[SpecError]:
    """Return the validated reference or the problems found in the spec."""
    try:
        spec = _read_spec(path)
    except SpecError as exc:
        return [exc]
    if isinstance(spec, list):
        return spec

    errors: list[SpecError] = []
    try:
        _read_playbooks(spec, path.parent)
    except SpecError as exc:
        errors.append(exc)
    errors.extend(_semantic_errors(spec))
    return errors or spec.ref


def _read_playbooks(spec: Spec, base: Path) -> dict[str, str]:
    for kind in spec.owns:
        if kind not in spec.playbooks:
            raise SpecError(f"playbooks.{kind}", "an owned task kind needs a playbook")
    text: dict[str, str] = {}
    for kind, name in spec.playbooks.items():
        if kind not in spec.owns:
            raise SpecError(f"playbooks.{kind}", "a playbook for a task kind the spec does not own")
        try:
            text[kind] = (base / name).read_text()
        except OSError as exc:
            raise SpecError(f"playbooks.{kind}", f"cannot read {name}: {exc}") from exc
    return text


def check(spec: Spec) -> None:
    """Refuse a spec that cannot work, naming the field. `load` runs it; so does an ablation."""
    for error in _semantic_errors(spec):
        raise error


def _semantic_errors(spec: Spec) -> Iterator[SpecError]:
    for validate in (
        _check_tools,
        _check_orchestrate,
        _check_figures,
        _check_gather,
        _check_chain,
        _check_retrieve,
        _check_vote,
        _check_investigate,
        _check_expect,
        _check_kind_args,
        _check_kinds,
    ):
        try:
            validate(spec)
        except SpecError as exc:
            yield exc


def _check_kind_args(spec: Spec) -> None:
    unknown_kind_args = sorted(set(spec.kind_args) - set(spec.kinds))
    if unknown_kind_args:
        raise SpecError("kind_args", f"keys must be in kinds: {unknown_kind_args}")


def _check_kinds(spec: Spec) -> None:
    if spec.output == "proposal" and not spec.kinds:
        raise SpecError("kinds", "a proposal spec needs at least one kind")


def _check_tools(spec: Spec) -> None:
    for i, name in enumerate(spec.tools):
        if name in GATE_WRITE_TOOLS:
            raise SpecError(f"tools[{i}]", f"{name!r} is a gate tool; the tool port reaches read tools only")


def _check_gather(spec: Spec) -> None:
    seen: set[str] = set()
    for i, step in enumerate(spec.gather):
        if step.tool not in spec.tools:
            raise SpecError(f"gather[{i}].tool", f"{step.tool!r} is not in tools")
        if step.into in seen:
            raise SpecError(f"gather[{i}].into", f"{step.into!r} is used twice")
        seen.add(step.into)
        _check_task_args(f"gather[{i}]", step.args)


def _check_task_args(where: str, args: dict[str, Any]) -> None:
    for key, value in args.items():
        if isinstance(value, str) and value.startswith(TASK_PREFIX) and not _task_path_ok(value):
            raise SpecError(f"{where}.args.{key}", f"{value!r} is not a path into the task")


def _check_chain(spec: Spec) -> None:
    chain = spec.chain
    if chain is None:
        return
    gathered = {step.into for step in spec.gather}
    if chain.tool not in spec.tools:
        raise SpecError("chain.tool", f"{chain.tool!r} is not in tools")
    if chain.tool in {step.tool for step in spec.gather}:
        raise SpecError(
            "chain.tool",
            f"{chain.tool!r} is also in gather; free text must reach the model only through the chain",
        )
    if chain.into in gathered:
        raise SpecError("chain.into", f"{chain.into!r} is used by gather")
    _check_task_args("chain", chain.args)
    if not chain.match:
        raise SpecError("chain.match", "a chain with no match checks nothing; match at least one field")
    for key, field in chain.fields.items():
        if field.boolean is None and key not in chain.match:
            raise SpecError(
                f"chain.fields.{key}",
                "an enum or integer field needs a path in match; only a boolean may go unmatched",
            )
    for key, path in chain.match.items():
        if key not in chain.fields:
            raise SpecError(f"chain.match.{key}", "is not one of the chain's fields")
        if path.split(".")[0] not in gathered:
            raise SpecError(
                f"chain.match.{key}", f"{path!r} does not start at a gathered name ({sorted(gathered)})"
            )


def _check_retrieve(spec: Spec) -> None:
    retrieve = spec.retrieve
    if retrieve is None:
        return
    gathered = {step.into for step in spec.gather}
    named = gathered | ({spec.chain.into} if spec.chain else set())
    if retrieve.tool not in spec.tools:
        raise SpecError("retrieve.tool", f"{retrieve.tool!r} is not in tools")
    if retrieve.tool in {step.tool for step in spec.gather}:
        raise SpecError("retrieve.tool", f"{retrieve.tool!r} is also in gather; retrieval reads it itself")
    if retrieve.into in named:
        raise SpecError("retrieve.into", f"{retrieve.into!r} is used by gather or chain")
    for i, path in enumerate(retrieve.terms):
        if path.split(".")[0] not in named:
            raise SpecError(
                f"retrieve.terms[{i}]", f"{path!r} does not start at a gathered name ({sorted(named)})"
            )
    for kind in retrieve.kinds:
        if kind not in spec.owns:
            raise SpecError("retrieve.kinds", f"{kind!r} is not in owns")
    for kind in retrieve.cite:
        if kind not in spec.kinds:
            raise SpecError("retrieve.cite", f"{kind!r} is not in kinds")


def _check_investigate(spec: Spec) -> None:
    loop = spec.investigate
    if loop is None:
        return
    for kind in loop.kinds:
        if kind not in spec.owns:
            raise SpecError("investigate.kinds", f"{kind!r} is not in owns")
    gathered = {step.into for step in spec.gather}
    other_tools = {step.tool for step in spec.gather}
    other_tools |= {spec.chain.tool} if spec.chain else set()
    other_tools |= {spec.retrieve.tool} if spec.retrieve else set()
    taken = (
        gathered
        | ({spec.chain.into} if spec.chain else set())
        | ({spec.retrieve.into} if spec.retrieve else set())
    )
    labels = {step.label for step in spec.gather}
    labels |= {spec.chain.label} if spec.chain else set()
    labels |= {spec.retrieve.label} if spec.retrieve else set()
    labels |= {MEMORY_LABEL} if spec.memory == "ledger" else set()
    seen_tools: set[str] = set()
    for i, item in enumerate(loop.tools):
        where = f"investigate.tools[{i}]"
        if item.tool in GATE_WRITE_TOOLS:
            raise SpecError(
                f"{where}.tool", f"{item.tool!r} is a gate tool; the loop reaches read tools only"
            )
        if item.tool not in spec.tools:
            raise SpecError(f"{where}.tool", f"{item.tool!r} is not in tools")
        if item.tool in other_tools:
            raise SpecError(f"{where}.tool", f"{item.tool!r} is also read by gather, chain or retrieve")
        if item.tool in seen_tools:
            raise SpecError(f"{where}.tool", f"{item.tool!r} is listed twice")
        if item.label in labels:
            raise SpecError(
                f"{where}.label", f"{item.label!r} is already the label of another part of the prompt"
            )
        if item.into in taken:
            raise SpecError(f"{where}.into", f"{item.into!r} is used twice")
        seen_tools.add(item.tool)
        taken.add(item.into)
        labels.add(item.label)
        _check_investigate_args(where, item.args, gathered)


def _check_figures(spec: Spec) -> None:
    figs = spec.figures
    if figs is None:
        return
    if spec.output != "report":
        raise SpecError("figures", "figures count the facts of a report; the spec must have output: report")
    _check_figures_alone(spec)
    gathered = {step.into for step in spec.gather}
    for name, item in figs.slices.items():
        where = f"figures.slices.{name}"
        if re.fullmatch(r"[a-z][a-z_]*", name) is None:
            raise SpecError(where, "a slice name is lowercase letters and underscores")
        if item.source.split(".")[0] not in gathered:
            raise SpecError(
                f"{where}.from", f"{item.source!r} does not start at a gathered name ({sorted(gathered)})"
            )
        for field in item.by:
            if field not in figures_mod.ALLOWED_BY:
                raise SpecError(
                    f"{where}.by",
                    f"{field!r} is not a field a table may group by {list(figures_mod.ALLOWED_BY)}",
                )
        if len(set(item.by)) != len(item.by):
            raise SpecError(f"{where}.by", "a field is listed twice")


def _check_figures_alone(spec: Spec) -> None:
    """Figures replace the prompt's reads with count tables, and a redraft would be prose no one checked,
    so a spec that also adds text to the prompt or revises a draft is refused."""
    used = {
        "memory": spec.memory != "none", "chain": spec.chain is not None,
        "retrieve": spec.retrieve is not None, "investigate": spec.investigate is not None,
        "vote": spec.vote is not None, "reflect": spec.reflect is not None,
    }  # fmt: skip
    for field, on in used.items():
        if on:
            raise SpecError(field, "is not supported with figures: the prompt holds the count tables only")


def _check_orchestrate(spec: Spec) -> None:
    if spec.orchestrate is None:
        return
    if spec.output != "report":
        raise SpecError("orchestrate", "workers write a report; the spec must have output: report")
    if spec.kinds:
        raise SpecError(
            "kinds", "an orchestrating agent writes a report and proposes nothing: kinds must be empty"
        )
    if spec.figures is None:
        raise SpecError("orchestrate", "the workers need `figures` to say what they may state")
    if spec.orchestrate.max_workers > len(spec.figures.slices):
        raise SpecError("orchestrate.max_workers", "is more than the number of figures slices")


def _check_investigate_args(where: str, args: dict[str, str], gathered: set[str]) -> None:
    """Every argument is a path into the task or into a gathered value; none is a literal."""
    for key, ref in args.items():
        if ref.startswith(TASK_PREFIX):
            if not _task_path_ok(ref):
                raise SpecError(f"{where}.args.{key}", f"{ref!r} is not a path into the task")
        elif ref.split(".")[0] not in gathered:
            raise SpecError(
                f"{where}.args.{key}", f"{ref!r} must start at task. or a gathered name ({sorted(gathered)})"
            )


def _check_vote(spec: Spec) -> None:
    when = spec.vote.when if spec.vote else None
    if when is not None and when.path.split(".")[0] not in {step.into for step in spec.gather}:
        raise SpecError("vote.when.path", f"{when.path!r} does not start at a gathered name")


def _task_path_ok(ref: str) -> bool:
    path = ref[len(TASK_PREFIX) :]
    return any(path == root or path.startswith(root + ".") for root in TASK_ROOTS)


def _check_expect(spec: Spec) -> None:
    into = {step.into for step in spec.gather}
    for key, path in spec.expect.items():
        if path.split(".")[0] not in into:
            raise SpecError(f"expect.{key}", f"{path!r} does not start at a gathered name ({sorted(into)})")


def resolve_args(args: dict[str, Any], task: dict[str, Any]) -> dict[str, Any]:
    """The gather arguments with each `task.<path>` replaced by the task's value."""
    out: dict[str, Any] = {}
    for key, value in args.items():
        if isinstance(value, str) and value.startswith(TASK_PREFIX):
            out[key] = lookup({"task": task}, value)
        else:
            out[key] = value
    return out
