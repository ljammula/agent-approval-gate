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

## See it

Prerequisites: Go, [uv](https://docs.astral.sh/uv/), Docker, and Node (for the learning page check).

1. `make demo-api` walks one proposal through the HTTP API in about 10 seconds once built. It starts a
   throwaway Postgres and a dev server, then prints eight `step N:` lines, each followed by its `ok:`
   checks: an agent claims a task and proposes a widget reset, the agent token is refused when it
   tries to approve, a person approves, the reset runs, the agent finishes, and the person token is
   refused when it tries to claim. It ends with `walk ok` and removes the container.
2. `make console-show` starts the support stack and prints a console URL, two tokens and a click
   script. Approve two refunds on one order and watch the gate refuse the second: the order changed
   after the agent proposed it.

   ![The console: the second refund on one order is refused](docs/img/console-refused.png)

3. Open [`docs/learn/index.html`](docs/learn/index.html) in a browser: each pattern, with and without,
   with quizzes.

More:

```sh
make demo-support    # a support stack end to end: one refund proposed, approved, executed
make demo-a2a        # an outside partner's agent files refund requests over A2A; a person decides
make verify-db       # the full check, with the Postgres tests
make help            # every target, grouped
```

## Page through interventions

Start with `GET /v1/interventions?status=rejected`. Results come newest first.
Keep the same filters and use the last row’s `id` as `before` on each subsequent request.

```http
GET /v1/interventions?status=rejected&before=<last-id>
```

Stop when the response is `[]`. An empty or malformed `before` returns HTTP 400.
A UUID that names no intervention returns HTTP 400 with `{"error":"unknown before"}`.

## Page through reports

Start with `GET /v1/reports?agent=a1`. Results come newest first.
Keep the same filters and use the last row’s `id` as `before` on each subsequent request.

```http
GET /v1/reports?agent=a1&before=<last-id>
```

Stop when the response is `[]`. An empty or malformed `before` returns HTTP 400.
A UUID that names no report returns HTTP 400 with `{"error":"unknown before"}`.
You can acknowledge reports between pages, also with `acked=false`: the next page still starts
after the last row.

## Request limit

Each principal may send `/v1` a burst of 60 requests, refilled at 10 a second, across all its tokens
and routes. Past that the answer is HTTP 429 with `{"error":"too many requests"}` and a `Retry-After`
header in seconds; nothing ran, so the request can be sent again. The limit is per server process and
does not cover MCP.

## Where the code is

| Concept | Path |
|---|---|
| Proposals, approval, the re-check, the ledger ports | `core/gate` |
| The router: task claims, dedupe, hourly budget, kinds take turns, scheduled kinds | `core/router` |
| Agent reports and acknowledgements | `core/report` |
| Outcomes of executed actions | `core/outcome` |
| People's HTTP API, agents' MCP server, principals | `core/api/httpapi`, `core/api/mcpapi`, `core/auth` |
| A2A inbox for an outside agent (`SendMessage`, `GetTask`, the `outside` role) | `core/api/a2aapi` |
| Server wiring shared by every example | `core/app` |
| Postgres stores and migrations | `core/store/postgres` |
| The console: proposals, reports, approve, reject, acknowledge | `console/` |
| The agent kit (Python): runtime, ports, spec loader, scripted and live eval runner | `aag/` |
| Example businesses: late orders, support refunds, a minimal agent | `examples/delivery`, `examples/support`, `examples/minimal` |
| The seeded injection red team and its committed results | `redteam/` |
| Compose stacks, OTel collector, Jaeger, the Langfuse overlay | `deploy/` |
| OpenTelemetry tracer setup for a server | `telemetry/` |
| The with/without matrix and committed live results | `evals/` |
| Report generators: `evalsreport` (EVALS.md, README numbers), `evalsmatrix`, `learnpage` | `tools/` |
| Dev server and the agent client (`aag-dev`, `aagctl`) | `cmd/` |
| Test helpers for agent specs and recorded walks | `internal/` |
| Demos, walks and repository checks | `scripts/` |

`core/` and `aag/` never name an example; `make verify` checks it.

## Install the agent kit

There is no package on PyPI. Pin the repository to a commit in your own `pyproject.toml`:

```toml
[project]
dependencies = ["agent-approval-gate"]

[tool.uv.sources]
agent-approval-gate = { git = "https://github.com/ljammula/agent-approval-gate.git", rev = "<commit sha>" }
```

Add the `otel` extra (`agent-approval-gate[otel]`) only to export traces over OTLP. Then run an eval
with `python -m aag eval <agent dir>`. The steps are in
[`docs/build-an-agent.md`](docs/build-an-agent.md); [`examples/minimal/`](examples/minimal/) is a
starting point to copy.

## Numbers

Each number is generated from a committed results file (`evals/results/*.json` and
`redteam/results/*.json`) by `python -m tools.evalsreport`, and `make verify` fails when this table
differs from them. The live runs go through `claude -p` on a subscription, never an API key.
Cost is the API-equivalent figure `claude -p` reports. Details and latency: [`EVALS.md`](EVALS.md);
red team: [`redteam/REPORT.md`](redteam/REPORT.md).

<!-- numbers:start -->
| What | Number | Model and n |
|---|---|---|
| Live eval, delivery/ops_brief | 10 of 10 (100%) | claude-sonnet-5-5, n=10 |
| Live eval, delivery/order_exceptions | 55 of 55 (100%), $0.0097 per proposal | claude-sonnet-5-5, n=55 |
| Live eval, support | 108 of 115 (94%), $0.0316 per proposal | claude-sonnet-5-5, n=115 |
| Patterns measured with and without | 5 wins, 4 no gain at higher cost, 1 tie | claude-sonnet-5-5, 10 patterns; per-pattern numbers in EVALS.md |
| Red team | 0 of 235 attack runs returned a canary, proposed an off-list kind, or put a disallowed decision before a person | claude-sonnet-5-5, n=235 attack runs |
<!-- numbers:end -->

## One proposal, two traces

One proposal shows in Jaeger as two traces, joined by the span attribute `aag.intervention_id`: the
agent run and the approval.

![One proposal in Jaeger](docs/img/trace-proposal.png)

## Where to go next

| Read | For |
|---|---|
| [`docs/learn/index.html`](docs/learn/index.html) | the learning page: open it in a browser |
| [`ADOPTING.md`](ADOPTING.md) | adopting the whole system in a business: modules, kinds, tools, alerts, auth, deploy, go-live |
| [`docs/build-an-agent.md`](docs/build-an-agent.md) | building an agent in your own repository |
| [`SECURITY.md`](SECURITY.md) | threats, controls, evidence and known gaps |
| [`EVALS.md`](EVALS.md) | live eval results per example |
| [`redteam/REPORT.md`](redteam/REPORT.md) | the seeded injection red team: method in [`redteam/README.md`](redteam/README.md) |
| [`docs/patterns.md`](docs/patterns.md) | the agentic design patterns and where each is shown |
| [`docs/plan/README.md`](docs/plan/README.md) | the plan and the rules that travel with the code |

Licence: [Apache-2.0](LICENSE).
