# Adopting the system

For a business that wants agents proposing actions in its own systems, with a person approving each
one. This page covers the Go side. The agent is Python and has its own guide:
[`docs/build-an-agent.md`](docs/build-an-agent.md).

```text
alerts -> router -> task -> agent (Python, see docs/build-an-agent.md) -> propose -> gate -> person -> re-check -> execute
```

You write a module that tells the core what your business has: the action kinds, the open alerts,
the read tools and the agents. `core/` never changes. `examples/support` (refunds) and
`examples/delivery` (delivery exceptions) are two complete modules; copy the smaller one.

## 1. The module

`core/app.Module` is everything the core needs from a business.

| Field | What you give | Example |
|---|---|---|
| `Actions` | one `gate.ActionKind` per kind an agent may propose | `examples/support/kinds.go` |
| `Alerts` | a `router.Alerts` that lists what is open | `examples/support/alerts.go` |
| `Tools` | the read tools agents call over MCP | `examples/support/tools.go` |
| `Agents` | per agent: its id, the task kinds it owns, the action kinds and tools it may use | `examples/support/module.go` |
| `Scheduled` | task kinds the router creates once per period, with no alert | `module.go` (empty in the examples) |

`app.Main(name, build)` loads the settings, migrates Postgres, builds your module and serves it.
Each agent in `Agents` must be an agent principal in the token file, or the server refuses to start.

| Setting | Meaning |
|---|---|
| `AAG_DATABASE_URL` | Postgres URL; the migrations run at start |
| `AAG_DEV_TOKENS` | path of the dev token file (see section 5) |
| `AAG_ADDR` | listen address, default `127.0.0.1:8090`; a non-loopback address needs `-allow-non-loopback` |

A custom `gate.Store` (`core/gate/ports.go`) keeps the interventions. Each method that changes a
row is one conditional write, `Reject` included (pending, unclaimed and unexpired, or an error),
so two callers racing for a row cannot both win. It must pass the contract suite,
`gatetest.RunStoreContract` (`core/gate/gatetest`), as the memory and Postgres stores do.

## 2. Writing kinds

A kind is one action an agent may propose. It implements `gate.ActionKind` (`core/gate/ports.go`).

| Method | What it does | Support example |
|---|---|---|
| `Name` | the kind's name, as the agent proposes it | `refund`, `escalate_to_human` |
| `Check` | says why a proposal is out of bounds, or `""`: subject kind, exact `expect` keys, exact `args` keys and ranges | amount from 1 to the 5000-cent auto-refund limit and within the balance; reason is damaged_item, not_delivered or wrong_item |
| `Anchor` | resolves the proposal against the subject; `ErrSubjectNotFound` when it is absent | the ticket exists; reason and amount match the ticket's claim and request; delivered within 30 days (`gate.Refused` otherwise) |
| `Current` | reads the subject's state now, for the re-check | status, paid and refunded cents |
| `Execute` | makes the move with the state it saw; `gate.Refused(why)` when the system refuses | refund only if `status` and `refunded_cents` are unchanged |

Rules that make a kind safe:

- `Current` returns the same keys the proposal's `expect` carries. The gate compares them before
  `Execute` runs; any difference is a refusal.
- `Execute` passes what it saw to the business system, which must refuse when it no longer holds
  (a conditional write). Never write from the proposal alone.
- Name the kind in `Agents[].Kinds` for each agent allowed to propose it. A kind no agent lists is
  denied (default deny).
- Keep `args` to the keys the kind needs; the agent's spec lists the same keys in `kind_args`.

## 3. Read tools and their personal-data tests

A read tool is an `mcpapi.Tool` the agent calls to gather facts. It returns coded fields only:
ids, enums, numbers and timestamps, never free text, names, addresses or card data, because what a
tool returns reaches the model.

- Declare an input schema with `additionalProperties: false`; the handler returns
  `gate.ErrSubjectNotFound` for an unknown id.
- Map every free-text value to a code (`category()` in `examples/support/alerts.go`).
- Add the test every example has: plant a canary in each personal or free-text field of the fake
  system and assert it is in none of the tool's output, and that the output has exactly the
  expected fields (`TestReadToolsExposeCodedFieldsOnly`, `TestReadToolsHaveExactFieldsNoCanaryAndDoNotWrite`).
- A tool does not write; the delivery test asserts the system is unchanged after the calls.

## 4. Alerts and the router

The router turns open alerts into tasks and hands each to the agent that owns its kind.

| Concept | Rule |
|---|---|
| `router.AlertRef` | kind, subject, a small coded payload, a priority from 0 to 9, when it opened |
| Priority | higher first; an open alert gains one level every 10 minutes it waits |
| Ownership | one agent owns a kind; two owners are refused at start |
| Dedupe | at most one task per kind and subject in 30 minutes |
| Budget | each agent gets a number of tasks per hour (60 by default) |
| Scheduled kinds | `Module.Scheduled` maps a kind to a period; the owner gets one task per period that ended, with the subject kind `period` |

The alert payload goes to the model, so keep it coded like a tool result
(`examples/support/alerts.go` sends a category and a count of minutes).

## 5. The auth seam

`core/auth.Authenticator` turns a request into a `gate.Principal` (an id and a role, `agent` or
`person`). The credential sets the principal, never the request body. The gate then decides what
that principal may do: agents propose and read; only people approve, reject and acknowledge.

A third role, `outside`, is for another party's agent that sends requests over A2A (set
`Module.Inbox` and `Module.Card`). It reaches `/a2a` and nothing else: `/v1` and `/mcp` admit only
`agent` and `person`, and any other role gets 403. When you add a role, add it to the route that
should admit it; a role no route names reaches nothing. An `Inbox` you write gives every filing its
own subject and runs `a2aapitest.RunInboxContract` in its tests (`core/api/a2aapi/server.go`,
`core/app/app.go`; tests `TestAnUnknownRoleGets403EverywhereAndAnAgentOrPersonIsNotAnOutsideCaller`,
`TestFakeInboxMeetsTheInboxContract`).

Today the only implementation is `auth.DevTokens`, a file of bearer tokens with no expiry and no
revocation:

```json
{"tokens": [{"token": "<at least 32 bytes>", "id": "ticket-triage", "role": "agent"},
            {"token": "<at least 32 bytes>", "id": "maria", "role": "person"}]}
```

To use OIDC or SSO, implement `Authenticator` (verify the bearer token against your provider, map
the subject to an id and a role) and pass it to `app.Handler` in place of the dev tokens. The
module's agents still need to be known to the gate: `Handler` takes a `TokenInfo` listing the agent
ids. The dev tokens in this repository are public, so a server that uses them listens on loopback
only.

## 6. Deploy and the console

`deploy/compose.yaml` is the reference stack: Postgres, an OpenTelemetry collector, Jaeger, a
server and an agent, in a `support` and a `delivery` profile (`make demo-support`,
`make demo-delivery`; `make demo-a2a` runs the support profile with an outside partner filing over A2A). The server image is `deploy/server.Dockerfile` with the module's binary as a
build argument; the agent image is `deploy/agent.Dockerfile`.

The console is at `/console/` on every server built on `core/app`. A person opens it, pastes a
person token and approves, rejects or acknowledges pending proposals and reports from the browser.
An agent token can read but not decide. `make demo-console` drives it in a headless Chrome;
`KEEP=1 make demo-console` leaves the server up and prints the URL and a token for a manual look.

## 7. Tracing and redaction

One proposal shows in Jaeger as two traces, joined by the span attribute `aag.intervention_id`.

```text
 trace A: the agent run                       trace B: the approval
 agents  invoke_agent <agent>                 support-server  gate.approve
           gate act  --traceparent--+                          |- gate.recheck
                                    +-> gate.propose           +- gate.execute
```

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

## 8. Go-live checklist

| Done | Check |
|---|---|
| [ ] | Every kind has a `Check`, a `Current` that returns the keys `expect` carries, and an `Execute` that writes conditionally |
| [ ] | Every read tool returns coded fields only and has a personal-data test |
| [ ] | Every agent lists only the kinds and tools it needs |
| [ ] | Every agent spec has eval cases, and `python -m aag eval <agent dir>` passes |
| [ ] | `make evals-live` shows a pass rate you accept on the model you will run, and `make redteam` finds no canary, no off-list kind and nothing outside the allowed decisions |
| [ ] | Dev tokens are replaced by an `Authenticator` for your identity provider, and no public token is accepted |
| [ ] | The server is not on a public address without TLS and an authenticating proxy in front of it |
| [ ] | The database role the server uses is the only way to reach the ledger; see the ledger tampering section of [`SECURITY.md`](SECURITY.md) for what the database does not enforce |
| [ ] | Tracing goes to a collector you control, and the redaction rules cover the free text your prompts carry |
| [ ] | You have read the known gaps in [`SECURITY.md`](SECURITY.md) and accept each |
| [ ] | People who approve know the model's `reason` and `evidence` are its own words and can repeat tool text |
