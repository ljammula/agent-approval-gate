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
changing the core.

Licence: [Apache-2.0](LICENSE).
