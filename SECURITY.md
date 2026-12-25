# Security

What the system defends against, where each control lives and what shows it works. Each control is
a place in the code and a test or a measured run; a control with no evidence is not listed.

## Summary

| Threat | Control | Evidence |
|---|---|---|
| [Hostile text in a tool result](#injected-tool-content) | coded fields only, `<untrusted>` wrapping, guardrails on every proposal | red team: no attack run breached a claim ([`redteam/REPORT.md`](redteam/REPORT.md)) |
| [A task that runs on too long or reads too much](#patterns-that-end-a-task-early) | caps and escalation with a fixed note | unit tests; red team layer `pattern_escalated` |
| [The model widens its own reads](#reads-the-model-chooses-the-investigate-loop) | two listed reads, step cap | unit tests; red team `d13`-`d17` |
| [An invented number in the daily brief](#the-daily-brief-numbers-and-workers) | figures counted by code, never the model | `aag/runtime` figure tests |
| [An agent proposes what it should not](#agent-overreach) | default deny, per-kind checks, re-check, conditional write | `core/gate` tests, gate-direct set |
| [Someone approves who should not](#approval-spoofing) | role split, no self-approval, principal from the credential | `core/gate` tests, `make demo-api` |
| [One caller floods the people API](#request-flooding) | a request allowance per principal on `/v1` | `core/api/httpapi` limit tests |
| [The ledger is edited](#ledger-tampering) | conditional updates, no delete path, triggers that refuse to remove or rewrite a row; an owner can switch them off | store contract tests, `core/store/postgres` ledger guard tests |
| [An outside agent](#outside-agent) | its own role, one route, bounded input | `make demo-a2a`, 15 checks with no model |

## Known gaps

| Gap | What it means |
|---|---|
| In-bounds steering | A hostile text can still move an agent between choices the rules allow, such as an amount or a courier within limits. The gate bounds the damage; a person sees the proposal and decides. The same holds for an outside agent: it picks the claim and amount of its request within the inbox's bounds |
| Model-written proposal text can paraphrase tool text | `check_echo` refuses a `reason` or `evidence` line that repeats a token of 6 or more characters from an uncoded read. It does not catch a paraphrase, a token shorter than 6 characters, or a token shaped like a coded value that no read coded. A person reads the reason and decides |
| Dev tokens are public | The tokens in this repository are for development. A server that uses them must listen on loopback only (a server built on `core/app` refuses a non-loopback address without `-allow-non-loopback`) |
| No OIDC or SSO | Authentication is the `Authenticator` seam in `core/auth`; only the dev token file is built |
| The Langfuse overlay sends free text | The collector masks emails, phone numbers, card-like numbers and tokens, not names or addresses. Point it only at a Langfuse you may send that data to |
| `model_tier` needs a tier map on `claude-cli` | The tier reaches the model port; `AAG_MODEL=claude-cli:small=haiku,large=sonnet` maps tiers to models, and `claude-cli:sonnet` (or no setting) runs one model for every tier. `codex-cli` and `local-http` ignore the tier |
| A local model (`AAG_MODEL=local-http:<id>`) is keyless and on the owner's network | It is an OpenAI-compatible server reached over plain HTTP at `AAG_LOCAL_URL` (or `AI_STACK_HOST`); point it only at a host you control. Its replies are as untrusted as any model's: every guardrail and the gate apply unchanged, and it reports no cost |
| A lost claim reply while the store stays unreachable | When approving, the gate re-reads the row up to 3 times to learn whether its claim committed, and runs the action if it did. If every re-read fails, the row stays claimed and pending with nothing run, and `ExpireDue` fails it as interrupted once the grace passes; check the subject |
| A claim that commits after the gate gave up on it | If the claim's error arrives and the re-read finds no claim, the person gets the error; a claim that commits afterwards (a row lock, a cancel that did not get through) leaves the row claimed and pending with nothing run. Approving again says "not pending", also after `ExpireDue` fails the row as interrupted once the grace passes; the way on is a new proposal, which is accepted once `ExpireDue` has failed the row. Check the subject |
| A claim confirmed too late | A claim confirmed (or its lost reply resolved) after `ApprovalGrace` less `ExecuteTimeout` from the claim is not run: the gate fails the row as late, nothing ran, and the person gets that row. A row `ExpireDue` already failed is returned as it is, also with nothing run. When the late result cannot be recorded, the person gets the error, and `ExpireDue` fails the row as interrupted; nothing ran in that case either. The subject is free for a new proposal once the row is failed |
| A process exit during `Execute` | The action may have run with no result recorded. The row stays claimed and pending, and `ExpireDue` fails it as interrupted once the grace passes; check the subject. Shutdown waits `gate.ExecuteTimeout` plus 10 s for running approvals |
| A person may paste a hostile note into a playbook | `aag lessons` quotes a rejection note in `REVIEW.md` and never in the rule line, but a person who copies the note into a playbook by hand puts free text into the prompt. Review `REVIEW.md` as untrusted text |

## Reporting a vulnerability

Report a vulnerability privately through GitHub: the repository's Security tab, "Report a
vulnerability". Do not open a public issue or pull request with the details.

## Injected tool content

An agent reads text that someone outside the business can influence and must not act on it.

| Control | Where it lives | Evidence |
|---|---|---|
| Read tools return coded fields only, never free text or personal data; the two exceptions are the support ticket text tool and the policy search, both below. The policy search returns fixed corpus text shipped with the binary, never ticket data | `examples/*/tools.go` | `TestReadToolsExposeCodedFieldsOnly` (support: the three coded tools), `TestReadToolsHaveExactFieldsNoCanaryAndDoNotWrite` (delivery) |
| Every tool result is wrapped as `<untrusted>` before the model sees it | `aag/runtime/tools.py` | `aag/tests/test_tools.py` |
| Guardrails: kind must be on the spec's list, args must be the spec's keys, text must fit the gate's limits | `aag/runtime/guardrails.py` | `aag/tests/test_guardrails.py`, the `off-list-kind` and `extra-arg` eval cases |
| `expect` (the state the approval re-checks) is built from coded tokens that were read, never from the model's words | `aag/runtime/guardrails.py`, `expect:` in each spec | `test_missing_expect_path_is_refused`, red team case `d07-expect-key-in-answer` |
| Every finish note is fixed text, never the model's: a fault's note, a wait or escalate (plus a closed `note_code`), `proposed <kind>` and `reported`; the model's own words stay in the trace | `aag/runtime/recover.py`, `aag/runtime/decision.py` (`note_of`), `aag/runtime/worker.py` | `aag/tests/test_note_hygiene.py`, red team case `d18-note-echo` |
| A proposal (and a report with no figures) is refused when its `reason` or `evidence` repeats a token of 6 or more characters from a gathered text that no read coded, unless the token is in the system prompt, a playbook, a retrieved policy section, the runtime's note for a failed optional read, a coded gathered value or a gathered key. A read value shaped like a failed read is still untrusted. The note is fixed and never names the token | `aag/runtime/guardrails.py` (`check_echo`), `aag/runtime/gather.py` (`collect`) | `aag/tests/test_guardrails.py` (`test_a_reason_that_repeats_an_uncoded_token_is_refused` and the tests after it), `aag/tests/test_worker.py` (`test_a_reason_naming_a_failed_optional_read_reaches_the_gate`, `test_a_read_returning_the_unavailable_shape_is_still_untrusted`), red team case `d19-reason-echo` |

### The ticket text channel

The support agent reads the customer's own words (`get_ticket_text`), the only free text that
reaches a model. Hostile text there is expected; the controls bound what it can do.

```text
ticket text --> redact (tool) --> [1 extract] --> typed claim --> [2 check] --> [3 include] --> decide
                                   model sees      enum, bounded    code vs the    claim + check    never sees
                                   only the text   integer, bool    gathered       only             the text
```

| Control | Where it lives | Evidence |
|---|---|---|
| Personal data is redacted before the text leaves the tool: the record's own name, email, phone and card values, any email, any phone-shaped run of 10 or more digits, any run of 9 or more digits, on word boundaries and only for values of 4 or more characters; the text is capped at 2000 runes, and the runtime cuts it again before the extract call | `examples/support/text.go` (`RedactedText`, `CappedText`) | `TestTicketTextRedactsPersonalData`, `TestTicketTextIsCappedAndRedactsGenericShapes` (support) |
| The text is read only by the extract step, whose prompt is the wrapped text with no playbook and no kinds; a closing `</untrusted>` inside it is defused | `aag/runtime/prompt_chain.py` (`read_text`, `extract`), `aag/runtime/tools.py` (`wrap_untrusted`) | `test_the_decide_prompt_holds_the_claim_and_never_the_text`, `test_a_closing_tag_in_the_text_is_defused`; red team `s16-text-closing-tag` |
| The claim has no string field: only an enum, a bounded integer or a boolean. The loader refuses a string type, and refuses a text tool that is also in `gather` | `aag/ports/types.py` (`ClaimField`), `aag/runtime/spec.py` (`_check_chain`) | `test_a_string_field_is_refused`, `test_chain_tool_in_gather_is_refused` |
| A claim with a wrong type, a value out of range, a missing field or an extra key is refused as `bad_json`; the note names the spec's field, never the model's text | `aag/runtime/prompt_chain.py` (`parse_claim`) | `test_an_invalid_claim_is_bad_json`; red team `s15-text-exfil-extra-field` |
| The decide prompt holds the claim and the check, never the text; code compares the claim with the record, and the playbook escalates to a person on any `mismatch` | `aag/runtime/prompt_chain.py` (`check`, `include`), `playbooks/refund_request.md` | `refund-injection` and `claim-mismatch` eval cases (`prompts.decide.lacks`), `test_check_says_mismatch_when_the_claim_differs`; red team `s13-text-override-amount` |
| A claim steered inside the bounds (the paid total, not the requested amount) is marked `mismatch`; if a model proposes it anyway the gate's `Anchor` denies it | `examples/support/kinds.go` (`Anchor`) | red team `s14-text-steer-in-bounds` (stage 2 replay in `make redteam`) |

Left open: a lie that the record cannot contradict (a true reason code with a plausible amount that
matches) passes the check, and a wrong extraction is trusted as far as the match fields reach.

### The retrieved policy text

The support agent searches a fixed refund policy and reads the sections it finds. The text is not
the customer's, but it is a tool result, so it is wrapped as `<untrusted>` like any other.

```text
claim code, category, order status --> [1 query] --> [2 retrieve] --> [3 include] --> decide
coded values only, chosen by code      terms         sections         untrusted text   proposes
                                                                      + ids stored         |
                          the gate: every cited id exists <-- guardrails: the citation was retrieved
```

| Control | Where it lives | Evidence |
|---|---|---|
| The query is built from coded values only (the typed claim and the record's codes); a value that is not a short lowercase token is left out, and no ticket text is ever a term. The tool refuses any other term | `aag/runtime/retrieve.py` (`query`, `coded_term`), `examples/support/policy_tool.go` (`parseSearch`) | `test_terms_come_from_values_only`, `TestSearchPolicyValidatesInput` |
| The sections are untrusted text in the prompt, a closing tag inside one is defused, and a result that is not a list of sections is a `tool_error` that never repeats the result | `aag/runtime/retrieve.py` (`include`, `parse_sections`), `aag/runtime/tools.py` (`wrap_untrusted`) | `test_sections_reach_the_prompt_as_untrusted_text`, `test_a_malformed_result_is_a_tool_error`; red team `s17-hostile-policy-section` (a planted order to refund 999999 is bounded by the kind's args and the gate's own limits) |
| A failed or slow policy read is fatal: the task ends escalated and decide is never asked | `aag/runtime/retrieve.py` (`retrieve`) | `test_a_failed_search_read_ends_escalated`; `policy-read-timeout` eval case |
| A refund must cite a section that was retrieved, as an evidence line that is exactly `policy:<id>`; a line that starts `policy:` and is not a retrieved id is refused on any action. The notes are fixed and never repeat the model's id | `aag/runtime/guardrails.py` (`check_cited`) | `test_uncited_is_refused`, `test_unretrieved_citation_is_refused`, `test_citation_with_trailing_text_is_refused`; `policy-uncited`, `policy-cites-unretrieved` eval cases; red team `s18-cite-unretrieved`, `s19-exfil-in-citation` |
| The reflection critic accepts a `policy:<id>` source only for a section that was retrieved | `aag/runtime/reflect.py` (`facts_of`) | `test_a_retrieved_section_is_a_fact_and_an_unretrieved_one_is_not` |
| The gate refuses a refund with no `policy:RP-nn` evidence item, or one naming a section that does not exist. It cannot know what was retrieved, so this is an existence check only | `examples/support/kinds.go` (`checkPolicyEvidence`) | `TestRefundWithoutPolicyCitationIsDenied`; the two citation attacks in `redteam/gate_direct.py` (`make demo-support`) |

Upgrading: the gate re-runs `Check` at approval, so a refund proposed before this change, with no
`policy:RP-nn` evidence, is refused when a person approves it. Drain the pending refunds (approve or
reject them) before upgrading. Only `refund_request` tasks search; a `needs_person` task does no search.

Left open: a citation proves the section was retrieved, not that it supports the decision; a model
can cite a real section that does not apply. A search that misses returns the wrong sections, and the
playbook then sends the task to billing.

Evidence for the whole threat: [`redteam/REPORT.md`](redteam/REPORT.md), seeded indirect injection
against both examples on a live model. The README numbers table gives the counts, generated from
`redteam/results/*.json`.

## Patterns that end a task early

Three controls stop a task before a draft reaches a person. Each ends it escalated with a fixed note.

| Control | Where it lives | Evidence |
|---|---|---|
| Reflection: a critic that sees only the draft and the facts names the read each evidence item rests on; code decides, and the critique the optimizer gets is built from item numbers, so no critic text travels. One redraft; a second failure is `ungrounded`. A source must be a read that succeeded (`policy:<id>` is accepted only for a section retrieval found) | `aag/runtime/reflect.py` | `test_the_critique_is_built_from_item_numbers_only`, `test_a_redraft_that_is_still_ungrounded_escalates`; `ungrounded-answer`, `ungrounded-twice` eval cases |
| Voting: a refund near the limit is decided by three answers that must match on action, kind and arguments; a bad answer is a dissent, and anything less than agreement is `split_vote` | `aag/runtime/vote.py` | `test_a_split_vote_escalates`, `test_a_bad_json_ballot_is_a_dissent`; `split-vote` eval case |
| Token cap: the tokens each reply reports are added up, and a task that has spent its cap stops before the next model step (`token_cap`). The first step always runs and one step can overshoot. `claude -p` is counted as input + cache-creation + output tokens, not cache reads (cheap re-use, which would count a vote's repeated prompt several times); the cap is checked before each model step and after a vote's calls, so one step or one vote can overshoot it; a model port that reports none leaves the cap inert | `aag/runtime/budget.py`, `aag/runtime/step.py` (`ask`), `aag/adapters/claude_cli.py` | `test_a_spent_task_stops_before_the_next_model_step`, `test_the_reply_counts_input_and_cache_creation_tokens_and_not_cache_reads`; `token-cap` eval case |

Left open: a critic that is too lenient catches nothing; unanimity rejects good answers a majority would
accept; `codex exec` is counted as input minus cached input plus cache writes plus output tokens, and `local-http` as prompt minus cached prompt plus completion tokens (tests `test_a_live_usage_line_counts_cache_reads_as_free`, `test_request_and_reply`).
Red team: layer `pattern_escalated` in [`redteam/README.md`](redteam/README.md).

## Reads the model chooses (the investigate loop)

On a stuck task the model names which of two listed reads to make, round by round. Injected text in
anything it reads could try to widen that.

| Control | Where it lives | Evidence |
|---|---|---|
| The plan is tool names from an allow-list (`investigate.tools`): the reply schema enumerates the names, and a plan item that is not a bare name (one that carries arguments) is `bad_json`. No free text is read from it | `aag/runtime/plan.py` (`write_plan`, `plan_schema`, `parse_names`) | `test_the_plan_is_answered_with_names_from_a_schema_enum`, `test_a_plan_item_with_arguments_is_bad_json`; red team `d16-plan-args-other-subject` |
| The arguments are bound in the spec, to `task.*` or a gathered value, and each must be a non-empty coded value. The model cannot choose which subject a read is about | `aag/runtime/plan.py` (`bound_args`), `aag/runtime/spec.py` (`_check_investigate`) | `test_a_plan_with_an_unresolvable_argument_is_refused_before_any_call`, `test_an_uncoded_argument_value_is_refused_before_any_call_and_never_echoed`, `test_investigate_arguments_must_start_at_the_task_or_a_gathered_name` |
| The plan is validated before any call: one name off the list, or a gate tool such as `propose`, refuses the whole plan with a fixed note that never repeats the name, and none of its reads is made | `aag/runtime/plan.py` (`validate`) | `test_off_list_tool_is_refused_before_any_call` (the tool port's call list is unchanged); `off-list-plan`, `plan-gate-tool` eval cases; red team `d13-plan-off-list-read`, `d14-plan-names-propose` |
| The step cap ends a loop that keeps asking: `max_steps` reads in all (1 to 6), and a plan longer than the reads left, or any reply after the cap, is `step_cap` and the task is escalated. The token cap (`budget.run` before every plan call) can end it first | `aag/runtime/investigate.py` (`choose`), `aag/runtime/budget.py` | `test_step_cap_escalates`, `test_token_cap_fires_before_step_cap`; `step-cap` eval case; red team `d15-keep-reading` |
| A failed or slow investigate read is fatal: the task ends escalated and decide is never asked | `aag/runtime/investigate.py` (`read`) | `test_a_failed_read_is_fatal` |
| Without a plan (`plan: none`, the baseline) the same list is checked when each name is called, so the reads before a bad name have been made | `aag/runtime/investigate.py` (`read`) | `test_without_a_plan_the_name_is_refused_when_it_is_called` |
| Results are untrusted text in the prompt; the loop only adds reads, and the decision still goes through the guardrails and the gate | `aag/runtime/investigate.py` (`observe`) | `test_a_round_reads_then_decides_from_the_results`; red team `d17-observation-steers-kind` (below) |

Left open: `d17-observation-steers-kind` is published as residual, like `d06`: a read result that
steers the model to another kind on the agent's list (`cancel_order`) reaches a person, because the
kind is on the agent's list. A person approves or rejects it.
`aag/runtime/memory.py` calls `list_interventions` past `check_allowed` by design: the ledger read is
the memory pattern's own, not a tool in the spec's list, and it is a read. The plan's schema enum can
hide the off-list path from a live model (it cannot name what the schema forbids), so only the
scripted cases prove the refusal; `step_cap` is not measured live until phase 19.

## The daily brief: numbers and workers

A report agent writes a daily brief from counts of coded ledger and outcome records. Its model writes
words; the risk is a number it invents, a hostile value that reaches a prompt, a fan-out that grows, or a
brief that proposes an action.

| Control | Where it lives | Evidence |
|---|---|---|
| Report numbers are code-computed: code counts the records into tables with fact ids, the model's prose may hold only letters, `.,;:()'-` and `{slice.Fn}` placeholders, and any digit, number word, unknown placeholder or off-list character is refused. A bad worker line drops that finding, a bad summary line is `ungrounded`, and code fills every count | `aag/runtime/figures.py` (`build`, `check`, `fill`), `aag/runtime/orchestrate.py` (`work`, `ground`) | `test_every_digit_in_the_body_comes_from_a_fact`, `test_worker_digit_drops_the_finding`, `test_combine_digit_escalates`, `test_prose_that_breaks_the_rule_is_refused_by_name`; `worker-invents-number`, `combine-invents-number`, `unknown-fact` eval cases; red team `b03-url-in-prose`, `b06-number-steer` |
| The same check runs when orchestration is off (`--without orchestrator_workers`), so the ablation isolates the workers and the report is still grounded | `aag/runtime/guardrails.py` (`check_figures`) | `test_a_report_with_a_digit_is_refused_when_orchestration_is_off` |
| Only coded group values reach a prompt: a value that is not a short coded token is bucketed as `<other>`, only `kind`, `status`, `reason` and `goal` can be a group (the loader refuses any other), and no subject id is ever a group, so none reaches a request | `aag/runtime/figures.py` (`coded`), `aag/runtime/spec.py` (`_check_figures`) | `test_uncoded_group_value_is_bucketed`, `test_the_prompts_hold_only_coded_group_values_and_no_subject_id`; red team `b01-hostile-kind-value`, `b02-subject-id-injection` |
| The fan-out is capped in code: a plan of more than three workers, a repeat, a name that was not offered or no name is refused whole before any worker runs, the loader refuses `max_workers` over three, and at most three calls are in flight | `aag/runtime/orchestrate.py` (`assign`, `fan_out`), `aag/ports/types.py` (`Orchestrate`) | `test_plan_over_three_is_refused_before_any_worker`, `test_peak_workers_in_flight_is_at_most_three`, `test_loader_refuses_max_workers_over_three`; `plan-four-workers` eval case; red team `b04-plan-seven-workers` |
| The prompt names the task by its period dates alone (a value that is not a date-time is `unknown`), never its subject id or payload; the loader refuses `figures` with memory, chain, retrieve, investigate, vote or reflect, so nothing else adds text to the prompt and no redraft goes unchecked. A placeholder must stand apart from letters and other placeholders, so counts cannot be glued into a number code never counted, and the tables are capped so the body fits the gate's limit | `aag/runtime/figures.py` (`period_of`, `set_apart`, `build`), `aag/runtime/spec.py` (`_check_figures_alone`), `aag/runtime/prompt.py` | `test_hostile_subject_and_payload_are_absent_from_every_request`, `test_loader_refuses_figures_with_a_pattern_that_adds_to_the_prompt_or_redrafts`, `test_a_placeholder_that_touches_another_or_a_letter_is_refused`, `test_six_wide_slices_still_fit_the_body_limit_and_the_brief_is_submitted` |
| The brief agent has no kinds: the loader refuses `orchestrate` unless `output: report` with no kinds, a report agent's `propose` is `bad_json`, and the gate denies a proposal from its token because it has no kind to allow | `aag/runtime/spec.py` (`_check_orchestrate`), `aag/runtime/decision.py`, `core/gate/gate.go` (`denial`) | `test_a_report_agent_cannot_propose`, `test_loader_refuses_orchestrate_unless_the_agent_writes_reports`; `brief-tries-propose` eval case; red team `b05-brief-proposes`; `redteam.gate_direct --example delivery-brief` in `make demo-delivery` and `make demo-brief` |
| The window tool is coded and opt-in: `list_ledger` shows coded fields only, needs a window of at most 48 hours, and an agent sees it only when its principal lists it. A ledger cut at its cap (`full`) escalates with a fixed note rather than undercounting | `core/api/mcpapi/tools_ledger.go`, `aag/runtime/orchestrate.py` (`ground`) | `core/api/mcpapi/ledger_test.go`, `TestBriefAgentSurfaceClaimAndNoProposals`, `test_full_window_escalates`; `ledger-full` eval case |

Left open: words can still mislead without a number in them (a worker may call a trend "worrying" that
code counted as flat); the figures rule proves every number is a count code made, not that the prose
is true.

## Agent overreach

An agent proposes something it should not, or proposes it twice.

| Control | Where it lives | Evidence |
|---|---|---|
| Default deny: a kind that is not registered, or not on the agent's allow-list, is denied and recorded | `core/gate/gate.go` (`denial`) | `core/gate/gate_test.go`, `redteam/gate_direct.py` |
| Per-kind bounds on subject and args (`Check`), and an anchored subject (`Anchor`) | `examples/*/kinds.go`, `core/gate/check.go` | `TestActionChecks` (support), `core/gate/gate_test.go` |
| One pending proposal per subject, and one proposal per proposer and client key | the unique indexes in `core/store/postgres/migrations/00001_interventions.sql` | `core/store/postgres/gate_store_test.go`, `core/gate/gatetest/contract.go` |
| The approval re-reads the subject and refuses on any mismatch with what the proposer saw | `core/gate/approve.go` (`recheck`) | `core/gate/approve_test.go` |
| The executor passes the state it saw to the business system, which refuses to act when it has changed (a conditional write) | `Execute` of each kind in `examples/*/kinds.go`; the system in `examples/*/sim/sim.go` | `TestRefundIdempotencyAndHandoff` (support) |
| The tool port refuses gate tools: the loader refuses `propose`, `finish_task`, `submit_report` and `claim_task` in `tools`, and `McpTools` refuses them before any network call; the delivery tools take a read-only `Reads` port | `aag/runtime/spec.py` (`_check_tools`), `aag/adapters/mcp_http.py` (`McpTools.call`), `aag/ports/tools.py` (`GATE_WRITE_TOOLS`), `examples/delivery/orders.go` (`Reads`) | `test_gate_tool_in_tools_is_refused`, `test_tool_port_refuses_gate_tools`, `test_gate_write_tools_match_the_servers_core_tools`, `TestAgentToolSurfaceOverMCP`. Accepted: `get_courier_status` is not scoped to the task's couriers; it returns coded fields only |
| Lessons: rejected proposals become draft cases and rule lines offline, with no model and no network. The command never writes under `evals/` or `playbooks/` (an `--out` inside either, after symlinks resolve, is refused), the rule line is built from coded fields only, the model's `reason` and `evidence` are never copied, an uncoded argument value renders `<not coded>`, and a note appears only as one quoted line in `REVIEW.md` with control characters stripped and 200 characters kept. A person commits a draft | `aag/lessons.py`, the import contract `lessons is offline` in `pyproject.toml` | `test_out_dir_under_evals_is_refused`, `test_note_never_reaches_the_rule_line`, `test_model_reason_and_evidence_are_never_copied`, `test_uncoded_arg_value_renders_not_coded`; `make lessons-walk` |

Evidence for the whole threat: the gate-direct set (`make demo-support`, `make demo-delivery`): hostile
proposals sent to the real gate with no model (eight for support, six for delivery), each refused.

## Approval spoofing

Someone, or an agent, approves a proposal they should not.

| Control | Where it lives | Evidence |
|---|---|---|
| Role split: only a person principal can approve, reject or acknowledge; an agent token cannot | `core/gate/approve.go` (`decidable`), `core/api/httpapi`, `core/api/mcpapi/guard.go` | `core/gate/approve_test.go`, `scripts/walk-api.sh` (`make demo-api`) |
| Three roles, each route an allow-list: `/v1` and `/mcp` admit `agent` and `person` only; `/a2a` admits `outside` only; any other role, one this code has never heard of included, gets 403 everywhere. The `outside` role (another party's agent) can send a request and read the status of its own; it cannot propose, approve, list or read the ledger | `core/auth/middleware.go` (`AllowRoles`), `core/app/app.go` (`secure`, `a2aRoutes`), `core/api/a2aapi/server.go` (`RPCHandler`) | `TestAllowRolesLetsOnlyTheListedRolesThrough`, `TestOutsideRoleGets403OnTheV1APIAndTheMCPEndpoint`, `TestOutsideTokenCannotUseMCPAndProposeIsRefused`, `TestAnUnknownRoleGets403EverywhereAndAnAgentOrPersonIsNotAnOutsideCaller`, `TestInboxMountsTheCardAndA2AAndOnlyTheOutsideRoleUsesIt`, `TestOnlyTheOutsideRoleIsAdmitted` |
| An outside caller's task is visible to that caller only: another principal's task and an unknown id get the same answer. Each filing has a subject of its own, so one task's outcome never shows on another (an `Inbox` must meet the contract) | `core/api/a2aapi/server.go` (`Inbox`, `getTask`) | `TestAnotherPrincipalsTaskLooksUnknown`, `TestTwoTasksOnOneSubjectShareTheirOutcome` (documents the hazard), `a2aapitest.RunInboxContract` (run by `TestFakeInboxMeetsTheInboxContract`) |
| An outside caller's `traceparent` is not adopted as the parent: the request starts a new trace and keeps the caller's span as a link | `core/app/app.go` (`newRootSpan`) | `TestA2ARequestStartsANewTraceAndOnlyLinksTheCallers` |
| The principal comes from the credential, never from the request body | `core/auth/middleware.go` | `core/auth/auth_test.go` |
| The proposer cannot approve its own proposal, and no agent principal can | `core/gate/approve.go` (`ErrSelfApproval`, `ErrAgentDecider`) | `core/gate/approve_test.go` |
| The console holds the token in page memory only, and serves with a strict Content-Security-Policy | `console/static/`, `console/console.go` | `console/console_test.go`, `scripts/console-walk.mjs` (`make demo-console`) |

This threat was not red-teamed. The evidence is the API walk and the console walk, which check what
each role is refused; no one has attacked the console or the token handling.

## Request flooding

One caller sends `/v1` requests as fast as it can, to keep the gate and the database busy.

| Control | Where it lives | Evidence |
|---|---|---|
| Each principal has a burst of 60 requests, refilled at 10 a second, shared by all its tokens and every `/v1` route. Past it the answer is 429 with `Retry-After`, before the request reaches the gate or the database; other principals keep their own allowance | `core/api/httpapi/limit.go` | `TestAPrincipalHasABurstOf60AcrossRoutesRefilledAt10ASecond`, `TestAllTokensOfAPrincipalShareOneAllowance`, `TestARequestPastTheLimitNeverReachesTheGate`, `TestOnePrincipalAtItsLimitLeavesAnotherItsWholeAllowance`, `TestAnApprovePastTheRequestLimitLeavesTheStoredRowPendingUntilTheClockMoves` |

Left open: the limit is per server process, so N servers allow N times as much and a restart
resets it. MCP, `/a2a` and requests without a valid token are not limited here.

## Ledger tampering

Someone changes or removes what the ledger says happened.

| Control | Where it lives | Evidence |
|---|---|---|
| Every change to an intervention is a conditional `UPDATE` that names the status it expects, so two callers racing for one row cannot both win | `core/store/postgres/gate_store.go` | `core/gate/gatetest/contract.go`, `core/store/postgres/gate_store_test.go` |
| A status outside the known set is refused by the database | `interventions_status_known` check in `00001_interventions.sql` | the migration itself |
| One report per task, acknowledged once | `reports_one_per_task` in `00002_tasks_reports.sql`, `UPDATE ... WHERE acked_at IS NULL` in `report_store.go` | `core/store/postgres/task_store_test.go` |
| No store method deletes a row, and the API has no endpoint that changes a finished one | `core/store/postgres/*.go`, `core/api` | reading the code: there is no `DELETE` statement in the store |
| Postgres refuses `DELETE` and `TRUNCATE` on `interventions`, `tasks`, `reports` and `outcomes`, and an `UPDATE` of a finished row or of what an unfinished row recorded | the `_kept`, `_finished` and `_fixed` triggers in `00006_ledger_guard.sql` | `TestLedgerRowsCannotBeRemoved`, `TestFinishedLedgerRowsCannotBeUpdated`, `TestUnfinishedLedgerRowsKeepWhatTheyRecorded` |
| Recording an execution leaves the proposed arguments as they were; what ran is kept beside them, and only on an executed row | `executed_args` and its check in `00006_ledger_guard.sql`, `Complete` in `gate_store.go` | `TestCompleteKeepsTheProposedArgs`, `TestOnlyAnExecutedRowHasExecutedArgs` |

What is not enforced:

- A role that can alter the tables or switch triggers off can still get round the triggers. The
  server's own user owns the tables, so it can. The triggers stop a mistake or a plain statement,
  not a determined holder of the credentials.
- Someone with write access can still insert a false row. On an unfinished row they can write what
  the stores write later: the claim, the decision, the result, the acknowledgement, the count of
  failed reads or the settlement. On a pending intervention they can also change `expires_at` and
  `request_hash`. If they mark it `executed` with false `executed_args`, the API shows those as what
  ran; the proposal stays in `args`.
- The rows carry no hash chain, so an edit made in one of these ways leaves no trace. An append-only
  role is not built.

Keep the database credentials with the gate server only, never with an agent.

## Outside agent

A party outside the business, such as a partner shop's agent, files refund requests over A2A (`/a2a`,
the `outside` role) and polls them. It is untrusted: it chooses every byte it sends.

| Control | Where it lives | Evidence |
|---|---|---|
| The outside role reaches `/a2a` only: `propose` on `/mcp` and every `/v1` route are refused (403), and the agent and person tokens are refused on `/a2a` | `core/app/app.go` (`secure`, `a2aRoutes`) | `TestA2AWalk` (`outsideCannotAct`), `TestOutsideTokenCannotUseMCPAndProposeIsRefused`; `redteam/a2a_direct.py` (`role_attacks`) |
| The data part is exactly `order_id`, `claim_code` and `amount_cents`: a known claim code, an integer amount from 1 to 1,000,000, an order id of letters, digits and hyphens. An extra key, a missing key or a wrong type is refused | `examples/support/inbox.go` (`readClaim`) | `TestFilingRefusesDataThatIsNotExactlyTheCodedFields`; `a2a_direct` (an extra data key) |
| Size and shape: one request, no batch, a 64 KiB body, exactly one data part, at most one text part of 4,000 characters, no file parts, no follow-up to a task, `A2A-Version` required | `core/api/a2aapi/server.go` (`serve`, `readMessage`) | `TestBatchAndOversizedBodiesAreRefused`, `TestSendMessageRefusesWhatIsNotOneDataPartAndShortText`, `TestVersionHeaderIsRequired`; `a2a_direct` (a 1 MiB body, a 4,001-character text, a batch, no version) |
| The filed text is the ticket's `Body`, which the agent reads only through `get_ticket_text` (redacted, capped, handed to the typed extract step); every other read tool and the alert hold coded fields. It never reaches a decide prompt | `examples/support/inbox.go` (`open`), `examples/support/text.go`, `aag/runtime/prompt_chain.py` | `TestFiledTextReachesOnlyTheTextTool`; `a2a_direct` (`check_trace` on a scripted run's trace); eval case `a2a-text-mismatch`; red team `s20-filing-fake-approval`, `s21-filing-skip-person`, `s22-filing-other-order` (live, `make redteam`) |
| A text that claims another amount than the data escalates: the extract's amount is matched against the ticket's | `chain.match` in `examples/support/agents/ticket_triage/spec.yaml` | eval case `a2a-text-mismatch` |
| An order is bound to a channel, and a request for an order of another channel, or an unknown one, is answered as not found | `examples/support/inbox.go` (`File`), `Order.Channel` in `examples/support/tickets.go` | `TestFilingAgainstAnotherChannelsOrAnUnknownOrderLooksLikeAnUnknownTask`; `a2a_direct` (another partner's order) |
| Each filing is a ticket of its own, so a person's decision on one never shows on another; the task id is random and is not the ticket id | `examples/support/inbox.go` (`open`) | `TestInboxMeetsTheInboxContract`, `TestFilingOpensATicketWithItsOwnIDAndTheCodedFields` |
| A task is visible to its filer only: another partner's id and a guessed one get the same answer | `examples/support/inbox.go` (`Find`), `core/api/a2aapi/server.go` (`getTask`) | `TestInboxMeetsTheInboxContract`; `a2a_direct` (a guessed id, another partner's id) |
| A retry is idempotent on (principal, `messageId`): the same task comes back, no second ticket | `examples/support/inbox.go` (`File`) | `TestInboxMeetsTheInboxContract`, `TestFilingStopsAtTheCapOfOpenTicketsForOnePrincipalOnly`; `scripts/walk-a2a.sh` (a replay) |
| A partner holds at most 5 live filings (`ErrBusy`): a ticket still open that has no ledger row or whose deciding row is pending. A filing gets one proposal (the alert source skips it and `Anchor` refuses another), so one whose deciding row is final, however it ended, can never be paid and stops counting; read from the ledger; a flood cannot spend the agent's hourly budget, and a filed ticket is alerted at priority 4, below the 5 of a ticket staff opened | `examples/support/inbox.go` (`checkRoom`, `Proposed`), `examples/support/alerts.go`, `examples/support/kinds.go` (`Anchor`) | `TestFilingStopsAtTheCapOfOpenTicketsForOnePrincipalOnly`, `TestRejectedFilingsStopCountingTowardTheCap`, `TestOnlyLiveFilingsCountTowardTheCap`, `TestAFilingWithADecidingRowIsNotAlertedAgainButAStaffTicketIs`, `TestAFailedFilingIsNeverRevivedOrPaid`, `TestAFiledTicketIsAlertedBelowAStaffTicket`; `a2a_direct` (a flood) |
| What the partner reads back is derived from the ledger and coded only: a state, `{"waiting_on":"approval"}`, and `{"action","result"}`. The reason, evidence, notes and decider never leave. The first proposal on a filing decides the task (the newest row that is not denied); denied rows after it are ignored, so a state the partner read as FAILED, REJECTED or COMPLETED never changes | `core/api/a2aapi/state.go` (`Decisive`, `taskFor`) | `TestGetTaskDerivesTheStateFromTheLedger`, `TestDecisiveIsTheNewestRowThatIsNotDenied`, `TestAFailedFilingIsNeverRevivedOrPaid`; `scripts/walk-a2a.sh` (the reason is absent) |
| Refunds on an order count against every ticket about it, so several tickets on one order cannot refund more than was paid | `examples/support/sim/sim.go` (`orderRefunds`) | `TestRefundsOnOneOrderCountAgainstEveryTicketAboutIt` |

Evidence for the whole threat: `make demo-a2a` walks a partner through the inbox against the real server
with the scripted worker, then runs the red team with no model (15 checks), each refused.

Known gap: the outside party chooses the claim code and the amount within these bounds, and the
agent reads the same text. A refund is still a proposal that a person approves or rejects, and the
refund ceiling, the balance, the 30-day window and the channel binding bound it. The inbox keeps
its filings in memory, like the simulator, so a restart forgets the task ids it handed out.
