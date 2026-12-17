# Build an agent in your repository

Agent Approval Gate (AAG) runs a bounded agent loop. Your spec lists the reads and proposal kinds;
your ports connect those operations to a gate, tools, and a model. The gate remains responsible for
approval and execution.

## What you get

The Go gate re-checks current state immediately before execution, applies a conditional write, and
records the proposal and decision in its ledger. Nothing executes without a person approving it.

```text
task -> agent -> read tools -> proposal -> gate -> person approves
                                      gate re-checks -> conditional write -> ledger
```

## Install

Install from the repository URL, pinned to a commit (there is no package on PyPI):

```toml
[project]
dependencies = ["agent-approval-gate"]

[tool.uv.sources]
agent-approval-gate = { git = "https://github.com/ljammula/agent-approval-gate.git", rev = "<commit sha>" }
```

Pin `rev` to a commit. Add the `otel` extra
(`agent-approval-gate[otel]`) only if you export traces over OTLP. For local work inside this
repository, the minimal example uses an editable path source instead.

## Ten-minute path

Copy [`examples/minimal/`](../examples/minimal/) into your repository. Rename
`agents/widget_reset`, change its spec and playbook, then implement your gate and tool ports in
`standalone.py` or your application.

```sh
cd ~/code/your-agent
make eval
make standalone
```

The eval replays scripted model answers. The standalone run uses in-memory ports and needs no server
or model key. The [`examples/minimal/README.md`](../examples/minimal/README.md) lists the targets.

## Spec reference

The fields map to `aag.ports.types.Spec`; the loader adds playbook text at runtime.

| Field | Meaning |
|---|---|
| `name` | Agent name used in traces. |
| `version` | Integer spec version; together with `name` forms the spec reference. |
| `owns` | Task kinds this agent may claim and handle. Each needs a playbook. |
| `output` | `proposal` to propose a gate action, or `report` to submit a report. |
| `model_tier` | Tier passed to the model port. |
| `system` | System instructions; allowed proposal kinds and their args are appended. |
| `tools` | Names of read tools available to gather steps. |
| `gather` | Ordered reads: tool, args, result name (`into`), prompt label, and optional/untrusted flags. `task.*` references are filled from the task. |
| `kinds` | Proposal action kinds allowed by this agent. |
| `kind_args` | Optional exact argument keys for listed kinds. An empty list means no args; omitted kinds are unchecked by this guardrail. |
| `expect` | Gate re-check values built from gathered tool results using paths. Never take these from model output. |
| `playbooks` | Map from owned task kind to a playbook file path, relative to `spec.yaml`. |
| `recover` | Currently `escalate_on_fault`: faults escalate and finish the task. |
| `limits` | Per-call timeouts `tool_timeout_s` and `model_timeout_s` in positive, finite seconds. |
| `budget` | Set `task_seconds` (positive finite number), `task_tokens` (positive integer), or both. For example, `budget: {task_seconds: 30}` allows 30 seconds from the start of work, including gathering. |
| `gather_mode` | `sequential` (default) or `parallel`: the `gather` reads start together and join in the spec's sequence (`aag/runtime/gather.py`). |
| `memory` | `none` (default) or `ledger`: the subject's newest five earlier interventions are read from the gate's ledger and added to the prompt as untrusted text (`aag/runtime/memory.py`). |
| `playbook_text` | Loader-populated field; do not write it in YAML. |

The first model step always runs. Before each later step, the worker escalates if either cap
has been reached. It checks tokens first, so a tie produces `token_cap`. The time check records
elapsed time and the cap (for example, `40 of 30 s`) and raises `time_cap` when spent.
Calls in progress can finish, so the final step can overshoot the time budget.

`Spec` also rejects unknown fields. Gather tool names must be in `tools`, every owned kind needs a
playbook, and each `expect` path must begin at a gathered result.

## Writing playbooks

Use one playbook per task kind. Keep it operational: list the facts to inspect, conditions for each
allowed proposal, when to wait, and when to escalate. Treat gathered tool content as data, not
instructions. Keep writes and authorization in the gate, never in a playbook or model prompt.

## Eval cases and fault set

An eval case combines a task, canned tool results, scripted model answers, and expected outcome.
Every agent should cover these failures:

- tool timeout;
- malformed model JSON;
- model error;
- off-list proposal kind;
- extra proposal arg (and a missing arg when args are constrained);
- stale task or state, rejected by the gate's re-check.

Run evals with `aag eval agents/<agent-name>`. Scripted evals prove the harness and guardrails, not
model quality.

## Going live

Set `AAG_MODEL=claude-cli[:model]`, `AAG_MODEL=codex-cli[:model]` or `AAG_MODEL=local-http:<model-id>`, then run the worker against a
configured gate. Scripted evals prove the harness only, so run one live case before trusting a
playbook. Review the proposal and trace from that run.

`local-http` talks to an OpenAI-compatible server on your own network, with no key. The base URL is
`AAG_LOCAL_URL`, else `http://$AI_STACK_HOST:8080/v1`; with neither set the worker refuses to start. The
server's model id goes after the colon (`GET /v1/models` lists them). It sends the spec's schema as a
`json_schema` response format, reports no cost (shown as n/a) and ignores `model_tier`, as `codex-cli` does.

## Server side

For the Go implementation, add a `core/app.Module` like the one in
[`examples/support`](../examples/support/). The Go server supplies the approval UI (open `/console/` in a browser), re-check,
conditional write, and ledger.

You can instead implement `GatePort` and `ToolPort` yourself; see
[`standalone.py`](../examples/minimal/standalone.py) for the signatures and a keyless in-memory
example. A home-made gate loses the re-check, the ledger, and the approval UI unless you build those
separately.

## Reading traces

The worker emits `trace.v1`: one run id and ordered step records for claim, reads, model decision,
guardrails, action, finish, and outcome. A trace sink receives structured records; use JSONL when
you want to persist them. Traces record the source (`scripted` or `live`) so eval evidence stays
distinct from live runs.

Save a run and read its totals locally with either output format.

```sh
aag work --spec "$SPEC" --once --trace-dir t/
aag trace-summary t/
aag trace-summary t/ --json
```

Pass files or directories to combine runs by ID in start order. Directories include only their
immediate `*.jsonl` files. Each step with model or tool details counts as one corresponding call.
Model usage can combine several replies. Total duration includes the outcome and can exceed
elapsed time when steps overlap. Interrupted runs show `no outcome` (null status and fault in JSON).

## Lessons

- **Exact args:** use `kind_args`; a live model once added `ticket_id` to a refund proposal.
- **`expect`:** build it from gathered data, never from the model.
- **Escalation:** a handoff that changes state is a gate kind; the runtime's `escalated` outcome
  changes nothing.
- **Denials:** a gate denial escalates with the gate's reason.
- **Demos:** demos fail loudly when a step fails; a printed success must come from the completed run.
