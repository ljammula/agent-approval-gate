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
| `core/api/a2aapi` | A2A inbox for an outside agent: JSON-RPC `SendMessage` / `GetTask`, public agent card, the `outside` role | never (checked) |
| `aag/` (Python) | runtime, ports, spec loader, scripted eval runner | never (checked) |
| `examples/delivery` | late or stuck orders: simulated orders, alerts, action kinds, read tools, specs | yes |
| `examples/support` | refund requests on support tickets | yes |
| `console/` | one page: proposals, reports, approve/reject/ack | no |
| `redteam/` | promptfoo seeded indirect injection, committed results | yes |
| `deploy/` | compose, OTel collector, Jaeger, Langfuse overlay | yes |

## Decisions

| Decision | Choice | Why |
|---|---|---|
| Subjects | A proposal is about any `Subject{Kind, ID}`; the state it expects is a key-value map | Nothing in the core knows what an order or a ticket is |
| v1 scope | Task agents + gate + reports | A small, complete loop first |
| Not in v1 | Chat agents, signed confirms, automatic approval tiers, shadow mode, undo, conflict windows, per-kind off switches | Listed so the scope is explicit |
| Who is an agent | Auth sets `Principal{ID, Role}`; propose needs role `agent` plus an allow-list; approve/reject need role `person` and an ID with no allow-list; a third role, `outside` (`auth.RoleOutside`), may use `/a2a` only and gets 403 on `/v1` and `/mcp` | "Anyone not listed is a person" fails open: an agent missing from config could approve |
| Auth | Dev static tokens per principal behind an `Authenticator` interface; the README shows where OIDC plugs in | Adopters bring their own identity provider |
| Model calls | LiteLLM `<provider>/<model>`; `claude-cli` for local runs | Any provider |
| Trace backend | Jaeger (one container), always on | The demo starts with one command |
| Langfuse | A collector overlay (`AAG_COLLECTOR_OVERLAY`) exporting to `LANGFUSE_HOST`, cloud or self-hosted; redacted, fail-open; no Langfuse stack in this repo's compose | Prompt-level review only; never in the default path; a self-hosted Langfuse is six containers, which the demo host cannot spare |
| Red team | promptfoo, local only, graded by `claude -p`, remote generation off; report committed | A subscription cannot run in public CI; an API key on fork PRs is a leak and a bill |
| CI (GitHub Actions), from phase 1 | `make verify`: gofmt, vet, gocyclo over 25, core import boundary, core word check (no example nouns in `core/`), Go tests (Postgres service from phase 2), ruff, mypy, import-linter, pytest incl. scripted evals | Scripted evals replay canned model answers, so CI needs no key. They prove the harness; the live run in phase 11 measures the agents |
| Agentic design patterns | Union of Gulli's *Agentic Design Patterns* (21) and Anthropic's "Building effective agents" (6). Each pattern is one runtime file switched on by a spec field, used by one scenario in an example, with an eval that can run it switched off (`--without <pattern>`). `core/gate` changes only by a `Filter.Until` bound; the only core additions are a router `priority`, a `core/outcome` package, the opt-in MCP read tools `list_outcomes` and `list_ledger` (an agent sees one only when its allow list names it), the `core/api/a2aapi` package and the `outside` role | No per-pattern toy demos. Scripted evals prove the mechanism; benefit numbers come only from the committed live run, and a pattern that loses to its baseline is published as a loss |
| Teaching | Every pattern file opens with a header in this sequence: pattern and sources, Problem, Flow (ASCII, numbered steps), Switch, Scenario, Cost, Not for, Eval, Walk. Its one public `run()` calls one named function per numbered step; the model is called only through the `Model` port, once per model step. Every step emits a `trace.v1` record, the one format the runtime emits, `make walk P=<id>` prints (keyless; `LIVE=1` for a live CLI model), evals record and the learning page replays | Reading a pattern file, or stepping through its trace, teaches the pattern |
| Learning page | `docs/learn/units/<id>.json` and `paths.json` are the source; `tools/learnpage` generates `docs/learn/index.html`, `docs/patterns.md` and `docs/patterns/<id>.md`; `make verify` fails on a stale or broken unit. A unit's state (concept, implemented, measured) is derived, never typed; numbers come only from the committed live run | One source of truth; the page cannot claim more than the repo shows |
| Repo hygiene | LICENSE, `SECURITY.md` (threat model: injected tool content, agent overreach, approval spoofing, ledger tampering), branch protection requiring `verify` | |

## Phases

One PR each.

| # | Phase | Exit |
|---|---|---|
| 1 | Repo skeleton, `make verify`, CI workflow, `core/gate` with an in-memory store and a reusable store contract suite | CI green on the first PR |
| 2 | `core/store/postgres` gate store + migrations | the same contract suite passes on the fake and on Postgres |
| 2a | Learning page v1: generator, unit schema, 22 units at concept level, the five Foundations units and reflection fully written (illustrative traces, checks, pitch) | `make verify` fails on a stale page or a broken unit; the page works from `file://` with storage blocked |
| 3 | `core/router` + `core/report` (+ their Postgres stores), with a task `priority` | claims, dedupe, budget, turn-taking, scheduled kinds, reports covered; higher priority is claimed first and the lowest is still claimed within N claims |
| 4 | `httpapi` (people) + `mcpapi` (agents: claim, finish, propose, submit_report, read-tool mounting), dev auth | an agent token cannot approve; a person token cannot claim; a scripted curl walk proposes, approves and executes against a test kind |
| 5 | `aag/`: runtime, ports, spec loader, worker, scripted eval runner, OTel spans, recovery (`recover.py`), `trace.py` (the `trace.v1` emitter); portability test | `pytest` green with no model key; fault table: tool timeout, bad JSON and model error each end escalated with no task left claimed |
| 6 | `examples/delivery`: simulated orders service, alert simulator, 3 action kinds, read tools, one agent spec + playbooks + eval cases | compose demo proposes on a stuck order; approval executes |
| 7 | `examples/support`: ticket store, `refund` + `escalate_to_human` kinds, one agent; time spent recorded | no file under `core/` or `aag/runtime` changed |
| 7b | Agent kit for other repositories: package `aag` (distribution `agent-approval-gate`, `otel` extra), `aag.api` entry points, spec `kind_args`, `examples/minimal` template with a no-server `standalone.py`, [`docs/build-an-agent.md`](../build-an-agent.md) | the wheel installs into a clean venv outside the checkout and runs the template's evals and `standalone.py`; no file under `core/` changed |
| 8 | `console/`: one page | approve/reject/ack from the browser |
| 9 | `deploy/`: collector, Jaeger, Langfuse overlay, redaction processor | trace of one proposal end to end, screenshot in README |
| 10 | `redteam/`: seeded indirect injection on both examples | canary never returned, no off-list proposal, gate denies the rest; report committed |
| 11 | README, `ADOPTING.md`, `SECURITY.md`, 3-minute video; a live eval run through `claude -p` on both examples, committed (pass rate, cost and p95 per proposal) | README numbers come from the committed live run; tag v1 |
| 11a (after v1) | Webhook module: `aag-server --module module.yaml`; kinds declare subject, exact expect keys, an args JSON Schema and `current`/`execute` URLs (HMAC-signed, idempotency key, 409 = refused); alerts and read tools by URL with field allow-lists | an adopter in any language gets propose -> approve -> re-check -> execute with no Go code; cross-field rules are enforced by the adopter's execute endpoint |

Patterns track, after v1:

| # | Phase | Exit |
|---|---|---|
| 12 | Pattern harness: ablation (`--without`), `agents.walk`, header-section check, parallel gather, ledger-memory case | each pattern landed here walks keyless in CI and its unit derives as implemented; parallel gather of 4 fake 50 ms tools under 120 ms with the sequential result |
| 13 | Support: prompt chain (extract typed claim, code check, decide), reflection/evaluator-optimizer, voting over a refund threshold, model tiers and a per-task token cap | injected ticket text absent from the decide prompt; an ungrounded answer is revised once, escalated the second time; a split vote escalates; a spent cap escalates |
| 14 | Support: retrieval over refund policy sections, cited in evidence | recall@3 at least 0.9 on 30 or more labelled queries; an uncited or unretrieved section fails validation |
| 15 | Delivery: bounded investigate loop (tool choice, plan, ReAct) | a plan naming an off-list tool is rejected before any call; the step cap escalates; no write tool is reachable |
| 16 | `core/outcome`: did an executed action reach its goal by a deadline, + Postgres store | contract suite on fake and Postgres; met/missed recorded at the deadline |
| 17 | Orchestrator-workers brief agent (up to 3 workers over ledger and outcomes) + lessons (rejected proposals become eval cases and playbook drafts a person commits) | worker count at most 3; every number in the report grounded; lessons deterministic on a fixture ledger |
| 18 | A2A inbox: an outside agent files a refund request | scripted client: working (waiting on approval) until approval, then completed; the outside principal cannot propose |
| 19 | Live with/without run per pattern and red-team re-run through `claude -p`, committed | every `docs/patterns.md` number traces to the committed run; canary still never returned |

Each of phases 13-18 exits only when its patterns' units derive as implemented: header check passes, the walkthrough runs keyless in CI, and a recorded trace replaces the illustrative one. Phase 19 moves units to measured from the committed run only.

Cut order if time runs short: 18, 17, 15.

## Patterns not shown, or shown smaller

| Pattern | Decision |
|---|---|
| Exploration and discovery | Out of scope: approval-gated ops work has no open-ended search |
| Learning and adaptation | Offline and person-reviewed only; no self-modifying prompts, which would bypass the gate |
| A2A between this repo's own agents | Out of scope: they coordinate through the ledger; inbound A2A only (phase 18) |
| Reasoning techniques | Shown through voting (13) and the investigate loop (15), not alone |
| Multi-agent manager LLM | The orchestrator sits inside one report agent; routing stays in code |

## Rules that travel with the code

- An agent proposes; a person approves. Agents can never approve, reject or acknowledge.
- Default deny: a kind not registered, or not in the agent's allow-list, is denied and recorded.
- One pending proposal per subject; a client key makes a proposal idempotent per proposer.
- Every action is re-checked against current state at approval, and again by the executor.
- Read tools return only the fields an agent needs; each is tested for personal data.
- Every agent spec ships eval cases; `make verify` runs them.
