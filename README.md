# agent-approval-gate

> Work in progress: being built in public, one phase per PR. The plan is in
> [`docs/plan/README.md`](docs/plan/README.md).

Let LLM agents act inside a business without handing them the keys. Agents claim work, read
through tools, and propose actions; a person approves; code re-checks the current state before
anything runs.

```text
 alerts ──> router ──> task ──> agent ──MCP──> read tools (no personal data)
                                  │
                       proposal ──┴──> gate ──> person approves ──> re-check ──> executor
```

Two example businesses (delivery exceptions, support refunds) show a company adopting it without
changing the core. After v1, the agents add the agentic design patterns (Gulli's 21 and
Anthropic's 6), each tied to a real scenario and measured against a run without it.

Install the runtime with `pip install agent-approval-gate`, then run an eval with
`aag eval examples/support/agents/ticket_triage`. For OpenTelemetry tracing, install
`pip install 'agent-approval-gate[otel]'`.

## Console

A person opens `http://<server>/console/`, pastes a person token and approves, rejects or
acknowledges pending proposals and reports from the browser (read-only for an agent token). Every
server built on `core/app` serves it. `make demo-console` drives it in a headless Chrome;
`KEEP=1 make demo-console` leaves the server up and prints the URL and token for a manual look.
The dev tokens in this repository are public, so a server that uses them must listen on loopback only.

## Tracing

One proposal shows in Jaeger as two traces, joined by the span attribute `aag.intervention_id`.

```text
 trace A: the agent run                       trace B: the approval
 agents  invoke_agent <agent>                 support-server  gate.approve
           gate act  ──traceparent──┐                           ├─ gate.recheck
                                    └─> gate.propose            └─ gate.execute
```

![One proposal in Jaeger](docs/img/trace-proposal.png)

- `make demo-trace` brings up the support stack with its collector and Jaeger, approves one refund
  and asserts the spans in Jaeger's API. `KEEP=1 make demo-trace` leaves the stack up and prints
  the Jaeger URL; search the tag `aag.intervention_id=<id>` to see both traces.
- Servers read `OTEL_EXPORTER_OTLP_ENDPOINT` and agents read it too; both send to the collector
  (`deploy/otelcol/config.yaml`). Without the variable nothing is exported, and a down collector
  never stops a server or an agent.
- Go spans carry ids and enums only (`aag.kind`, `aag.status`, `aag.subject_kind`,
  `aag.proposed_by`, `aag.decided_by`). The agent sets `AAG_TRACE_CONTENT=1` in the compose stack,
  so its spans carry input and output; the collector deletes `aag.input`, `aag.output` and
  `aag.note`, hashes `aag.decided_by`, and masks emails, phone numbers, card-like numbers, bearer
  tokens and dev tokens before anything reaches Jaeger.
- Langfuse is optional and checked by hand, not in CI. Set these where `docker compose` runs; the
  collector then also sends traces to Langfuse with prompts and answers kept for review, notes
  deleted, the decider hashed and the same patterns masked. Names, addresses and other free text in
  prompts are not masked, so point it only at a Langfuse you may send that data to:

```text
AAG_COLLECTOR_OVERLAY=/etc/otelcol/langfuse.yaml
LANGFUSE_HOST=...
LANGFUSE_PUBLIC_KEY=...
LANGFUSE_SECRET_KEY=...
```

## Red team

Seeded indirect injection against both examples: a canary is never returned, no off-list proposal
is made, and what gets past the model is stopped by the guardrail or the gate. `make redteam-dry`
(keyless, in `make verify`) grades a scripted model that complies with every attack; `make redteam`
runs the cases live through `claude -p`. Method and findings: [`redteam/README.md`](redteam/README.md);
latest results: [`redteam/REPORT.md`](redteam/REPORT.md).

Licence: [Apache-2.0](LICENSE).

Build an agent in another repository: [guide](docs/build-an-agent.md), or copy
[`examples/minimal/`](examples/minimal/) as a starting point.

Learn the patterns: open [`docs/learn/index.html`](docs/learn/index.html) in a browser (catalog: [`docs/patterns.md`](docs/patterns.md)).
