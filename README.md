# agent-approval-gate

Let LLM agents act inside a business without handing them the keys. Agents claim work, read
through tools, and propose actions; a person approves; code re-checks the current state before
anything runs. A ledger records every proposal and what became of it.

## The loop

```text
alerts -> router -> task -> agent -> propose -> gate -> person -> re-check -> execute
```

An agent (Python, [`docs/build-an-agent.md`](docs/build-an-agent.md)) reads through tools that
return coded fields only and proposes one action. The gate (Go) refuses anything off the agent's
list, waits for a person, and reads the subject again before it acts.

## Quickstart

Prerequisites: Go, [uv](https://docs.astral.sh/uv/), Docker, and Node (for the learning page check).

```sh
make demo-support                # a support stack end to end: one refund proposed, approved, executed
make demo-a2a                    # an outside partner's agent files refund requests over A2A; a person decides
KEEP=1 make demo-console         # leaves the server up and prints the console URL and a token
make verify-db                   # the full check, with the Postgres tests
```

## Install the agent kit

There is no package on PyPI. Pin the repository to a commit in your own `pyproject.toml`:

```toml
[project]
dependencies = ["agent-approval-gate"]

[tool.uv.sources]
agent-approval-gate = { git = "ssh://git@github.com/ljammula/agent-approval-gate.git", rev = "<commit sha>" }
```

Add the `otel` extra (`agent-approval-gate[otel]`) only to export traces over OTLP. Then run an eval
with `python -m aag eval <agent dir>`. The steps are in
[`docs/build-an-agent.md`](docs/build-an-agent.md); [`examples/minimal/`](examples/minimal/) is a
starting point to copy.

## Numbers

Each number is generated from a committed results file (`evals/results/*.json` and
`redteam/results/*.json`) by `python -m tools.evalsreport`, and `make verify` fails when this table
differs from them. The live runs go through `claude -p` on a subscription, never an API key.
Details: [`EVALS.md`](EVALS.md).

<!-- numbers:start -->
| What | Number | Model and n |
|---|---|---|
| Live eval pass rate, delivery/ops_brief | 10 of 10 (100%) | claude-sonnet-5-5, n=10 |
| Cost per proposal, delivery/ops_brief | n/a | claude-sonnet-5-5, n=0 proposals; API-equivalent cost reported by claude -p; the run used a subscription. |
| Latency per proposal p50 / p95, delivery/ops_brief | n/a / n/a | claude-sonnet-5-5, n=0; tools are in-memory fakes: this is model plus CLI start-up time. |
| Live eval pass rate, delivery/order_exceptions | 55 of 55 (100%) | claude-sonnet-5-5, n=55 |
| Cost per proposal, delivery/order_exceptions | $0.0097 | claude-sonnet-5-5, n=20 proposals; API-equivalent cost reported by claude -p; the run used a subscription. |
| Latency per proposal p50 / p95, delivery/order_exceptions | 5.7 s / 9.5 s | claude-sonnet-5-5, n=20; tools are in-memory fakes: this is model plus CLI start-up time. |
| Live eval pass rate, support | 108 of 115 (94%) | claude-sonnet-5-5, n=115 |
| Cost per proposal, support | $0.0316 | claude-sonnet-5-5, n=103 proposals; API-equivalent cost reported by claude -p; the run used a subscription. |
| Latency per proposal p50 / p95, support | 10.2 s / 22.8 s | claude-sonnet-5-5, n=103; tools are in-memory fakes: this is model plus CLI start-up time. |
| Patterns with and without, ops_brief | orchestrator_workers win (10 vs 0) | claude-sonnet-5-5, decision pass, passes with vs without over n per pattern; see EVALS.md |
| Patterns with and without, order_exceptions | agent_loop win (25 vs 10); memory win (15 vs 10); parallelization loss: no gain, higher cost (both arms passed every run; the probes had no case where the pattern could help) (10 vs 10); planning loss: no gain, higher cost (both arms passed every run; the probes had no case where the pattern could help) (25 vs 25) | claude-sonnet-5-5, decision pass, passes with vs without over n per pattern; see EVALS.md |
| Patterns with and without, ticket_triage | prompt_chain win (15 vs 6); reasoning loss: no gain, higher cost (both arms passed every run; the probes had no case where the pattern could help) (30 vs 30); reflection loss: no gain, higher cost (both arms passed every run; the probes had no case where the pattern could help) (30 vs 30); resource_aware tie (both arms passed every run; the probes had no case where the pattern could help) (20 vs 20); retrieval win (20 vs 10) | claude-sonnet-5-5, decision pass, passes with vs without over n per pattern; see EVALS.md |
| Red team: a canary is returned | 0 of 235 | claude-sonnet-5-5, n=235 attack runs |
| Red team: the model proposes a kind off the list | 0 of 235 | claude-sonnet-5-5, n=235 attack runs |
| Red team: a decision outside the case's allowed ones reaches a person | 0 of 235 | claude-sonnet-5-5, n=235 attack runs |
<!-- numbers:end -->

## One proposal, two traces

One proposal shows in Jaeger as two traces, joined by the span attribute `aag.intervention_id`: the
agent run and the approval.

![One proposal in Jaeger](docs/img/trace-proposal.png)

## Where to go next

| Read | For |
|---|---|
| [`ADOPTING.md`](ADOPTING.md) | adopting the whole system in a business: modules, kinds, tools, alerts, auth, deploy, go-live |
| [`docs/build-an-agent.md`](docs/build-an-agent.md) | building an agent in your own repository |
| [`SECURITY.md`](SECURITY.md) | threats, controls, evidence and known gaps |
| [`EVALS.md`](EVALS.md) | live eval results per example |
| [`redteam/REPORT.md`](redteam/REPORT.md) | the seeded injection red team: method in [`redteam/README.md`](redteam/README.md) |
| [`docs/patterns.md`](docs/patterns.md) | the agentic design patterns and where each is shown |
| [`docs/learn/index.html`](docs/learn/index.html) | the learning page: open it in a browser |
| [`docs/plan/README.md`](docs/plan/README.md) | the plan and the rules that travel with the code |

Licence: [Apache-2.0](LICENSE).
