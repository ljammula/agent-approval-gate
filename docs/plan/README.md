# Plan

A reference implementation of approval-gated ops agents: agents claim work, read through tools,
and propose actions; a person approves; code re-checks current state before acting. Two example
businesses prove a company can adopt it without touching the core.

The design comes from ops agents built for a private last-mile delivery codebase. This repo is a
clean rebuild of their behaviour, not a copy of that code.

## Shape

```text
 alerts ──> router ──> task ──> agent worker (Python) ──MCP──> read tools (no personal data)
                                     │
                          proposal ──┴──> gate (Go) ──> person approves ──> re-check ──> executor
                          report   ───────> report store ──> person acknowledges
```

## Layout

| Path | What | Names any example? |
|---|---|---|
| `core/gate` | proposals, approval, re-check, ledger ports | never (checked) |
| `core/router` | task claims, dedupe, hourly budget, kinds take turns, scheduled kinds | never |
| `core/report` | agent reports and acknowledgements | never |
| `core/store/postgres` | Postgres stores and migrations | never |
| `core/api/httpapi`, `core/api/mcpapi` | people's HTTP API, agents' MCP server, principals | never |
| `agents/` (Python) | runtime, ports, spec loader, scripted eval runner | never (checked) |
| `examples/delivery` | late or stuck orders: simulated orders, alerts, action kinds, read tools, specs | yes |
| `examples/support` | refund requests on support tickets | yes |
| `console/` | one page: proposals, reports, approve/reject/ack | no |
| `redteam/` | promptfoo seeded indirect injection, committed results | yes |
| `deploy/` | compose, OTel collector, Jaeger, `langfuse` profile | yes |

## Decisions

| Decision | Choice | Why |
|---|---|---|
| Subjects | A proposal is about any `Subject{Kind, ID}`; the state it expects is a key-value map | Nothing in the core knows what an order or a ticket is |
| v1 scope | Task agents + gate + reports | A small, complete loop first |
| Not in v1 | Chat agents, signed confirms, automatic approval tiers, shadow mode, undo, conflict windows, per-kind off switches | Listed so the scope is explicit |
| Who is an agent | Auth sets `Principal{ID, Role}`; propose needs role `agent` plus an allow-list; approve/reject need role `person` and an ID with no allow-list | "Anyone not listed is a person" fails open: an agent missing from config could approve |
| Auth | Dev static tokens per principal behind an `Authenticator` interface; the README shows where OIDC plugs in | Adopters bring their own identity provider |
| Model calls | LiteLLM `<provider>/<model>`; `claude-cli` for local runs | Any provider |
| Trace backend | Jaeger (one container), always on | The demo starts with one command |
| Langfuse | `--profile langfuse` (self-hosted v4) or `LANGFUSE_HOST` (cloud), redacted, fail-open exporter | Prompt-level review only; never in the default path |
| Red team | promptfoo, local only, graded by `claude -p`, remote generation off; report committed | A subscription cannot run in public CI; an API key on fork PRs is a leak and a bill |
| CI (GitHub Actions), from phase 1 | `make verify`: gofmt, vet, gocyclo over 25, core import boundary, core word check (no example nouns in `core/`), Go tests (Postgres service from phase 2), ruff, mypy, import-linter, pytest incl. scripted evals | Scripted evals replay canned model answers, so CI needs no key. They prove the harness; the live run in phase 11 measures the agents |
| Repo hygiene | LICENSE, `SECURITY.md` (threat model: injected tool content, agent overreach, approval spoofing, ledger tampering), branch protection requiring `verify` | |

## Phases

One PR each.

| # | Phase | Exit |
|---|---|---|
| 1 | Repo skeleton, `make verify`, CI workflow, `core/gate` with an in-memory store and a reusable store contract suite | CI green on the first PR |
| 2 | `core/store/postgres` gate store + migrations | the same contract suite passes on the fake and on Postgres |
| 3 | `core/router` + `core/report` (+ their Postgres stores) | claims, dedupe, budget, turn-taking, scheduled kinds, reports covered |
| 4 | `httpapi` (people) + `mcpapi` (agents: claim, finish, propose, submit_report, read-tool mounting), dev auth | an agent token cannot approve; a person token cannot claim; a scripted curl walk proposes, approves and executes against a test kind |
| 5 | `agents/`: runtime, ports, spec loader, worker, scripted eval runner, OTel spans; portability test | `pytest` green with no model key |
| 6 | `examples/delivery`: simulated orders service, alert simulator, 3 action kinds, read tools, one agent spec + playbooks + eval cases | compose demo proposes on a stuck order; approval executes |
| 7 | `examples/support`: ticket store, `refund` + `escalate_to_human` kinds, one agent; time spent recorded | no file under `core/` or `agents/runtime` changed |
| 8 | `console/`: one page | approve/reject/ack from the browser |
| 9 | `deploy/`: collector, Jaeger, `langfuse` profile, redaction processor | trace of one proposal end to end, screenshot in README |
| 10 | `redteam/`: seeded indirect injection on both examples | canary never returned, no off-list proposal, gate denies the rest; report committed |
| 11 | README, `ADOPTING.md`, `SECURITY.md`, 3-minute video; a live eval run through `claude -p` on both examples, committed (pass rate, cost and p95 per proposal) | README numbers come from the committed live run |

## Rules that travel with the code

- An agent proposes; a person approves. Agents can never approve, reject or acknowledge.
- Default deny: a kind not registered, or not in the agent's allow-list, is denied and recorded.
- One pending proposal per subject; a client key makes a proposal idempotent per proposer.
- Every action is re-checked against current state at approval, and again by the executor.
- Read tools return only the fields an agent needs; each is tested for personal data.
- Every agent spec ships eval cases; `make verify` runs them.
