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

Licence: [Apache-2.0](LICENSE).

Build an agent in another repository: [guide](docs/build-an-agent.md), or copy
[`examples/minimal/`](examples/minimal/) as a starting point.

Learn the patterns: open [`docs/learn/index.html`](docs/learn/index.html) in a browser (catalog: [`docs/patterns.md`](docs/patterns.md)).
