.PHONY: help policy-recall lessons-walk lessons-golden walk walks walk-record redteam redteam-dry agents-sync agents-lint agents-types agents-imports agents-words agents-test agents-evals agents-check demo-agent demo-delivery demo-brief demo-support demo-a2a demo-trace verify-db demo-api demo-console console-show console db-up db-down verify fmt-check vet cyclo imports words test learn learn-build learn-export check-install evals-live evals-patterns evals-report evals-report-check

AGENT_DIRS := examples/minimal/agents/widget_reset examples/delivery/agents/order_exceptions examples/delivery/agents/ops_brief examples/support/agents/ticket_triage
AGENT_DIRS_LIVE := examples/delivery/agents/order_exceptions examples/delivery/agents/ops_brief examples/support/agents/ticket_triage

##@ Checks
verify: fmt-check vet cyclo imports words learn console test agents-check walks lessons-walk  ## the full offline check: format, vet, complexity, imports, tests, agent kit, walks

fmt-check:
	test -z "$$(gofmt -l .)"

vet:
	go vet ./...

cyclo:
	go tool gocyclo -over 25 .

imports:
	scripts/check-core-imports.sh

words:
	scripts/check-core-words.sh core console

test:  ## Go tests with the race detector
	go test -race ./...
	@if [ -z "$$AAG_TEST_DATABASE_URL" ]; then echo "NOTE: Postgres tests skipped (AAG_TEST_DATABASE_URL unset); run make verify-db for the full check" >&2; fi

##@ Maintenance
# policy-recall prints recall@3 of the refund policy search per query group; it also runs in test.
policy-recall:  ## recall@3 of the refund policy search
	go test ./examples/support -run TestPolicyRecallAt3 -v

DB_URL := postgres://aag:aag@127.0.0.1:55432/aag?sslmode=disable

db-up:  ## start the throwaway Postgres container
	docker rm -f aag-test-db >/dev/null 2>&1 || true
	docker run -d --name aag-test-db -e POSTGRES_USER=aag -e POSTGRES_PASSWORD=aag -e POSTGRES_DB=aag \
		-p 127.0.0.1:55432:5432 postgres:17-alpine
	@n=0; until docker exec aag-test-db pg_isready -U aag -d aag -h 127.0.0.1 >/dev/null 2>&1; do \
		n=$$((n+1)); if [ $$n -ge 60 ]; then echo "aag-test-db not ready after 60 s" >&2; docker logs aag-test-db >&2; exit 1; fi; \
		sleep 1; done

db-down:  ## remove the throwaway Postgres container
	docker rm -f aag-test-db

##@ Checks
# verify-db is the full check: the Postgres tests run, and the container goes either way.
verify-db: db-up  ## verify with the Postgres tests, on a throwaway container
	AAG_TEST_DATABASE_URL='$(DB_URL)' $(MAKE) verify; rc=$$?; $(MAKE) db-down; exit $$rc

##@ Demos
# demo-api walks the API against a live dev server and a throwaway database; the container goes either way.
demo-api: db-up  ## walk one proposal through the HTTP API on a throwaway Postgres (about 10 s)
	AAG_DATABASE_URL='$(DB_URL)' scripts/walk-api.sh; rc=$$?; $(MAKE) db-down; exit $$rc

# demo-console drives the console in a headless Chrome against a live dev server and a throwaway database; the container goes either way.
demo-console: db-up  ## drive the console in headless Chrome against a live dev server
	AAG_DATABASE_URL='$(DB_URL)' scripts/demo-console.sh; rc=$$?; $(MAKE) db-down; exit $$rc

# console-show: three refund proposals wait, two on one partner order; the click script is printed (Ctrl-C stops it). CHECK=1 does the clicks over the API; SHOT=path.png writes a screenshot of the refusal.
console-show: ## a person approves two refunds on one order in the console; the gate refuses the second
	scripts/console-show.sh

# demo-agent runs the dev agent against a live dev server and a throwaway database; the container goes either way.
demo-agent: db-up  ## run the dev agent against a live dev server
	AAG_DATABASE_URL='$(DB_URL)' scripts/demo-agent.sh; rc=$$?; $(MAKE) db-down; exit $$rc

demo-delivery:  ## delivery example end to end (no brief worker)
	scripts/demo-delivery.sh

# demo-brief runs the daily brief worker on a 60 s period (about two minutes); demo-delivery leaves it out so it stays quick.
demo-brief:  ## daily brief worker on a 60 s period (about 2 min)
	scripts/demo-brief.sh

demo-support:  ## support stack end to end: one refund proposed, approved, executed
	scripts/demo-support.sh

# demo-a2a walks an outside partner's agent through the support server's A2A inbox, then runs the red team against it.
demo-a2a:  ## an outside partner files refund requests over A2A, then the red team runs
	scripts/walk-a2a.sh

# demo-trace asserts in Jaeger that one proposal shows as two joined traces; KEEP=1 leaves the stack up, SHOT=1 writes docs/img/trace-proposal.png.
demo-trace:  ## assert in Jaeger that one proposal is two joined traces
	scripts/demo-trace.sh

##@ Checks
agents-check: agents-sync agents-lint agents-types agents-imports agents-words agents-test agents-evals evals-report-check redteam-dry  ## agent kit checks: lint, types, imports, tests, scripted evals, report, dry red team

agents-sync:
	uv sync --locked

agents-lint:
	uv run --locked ruff check aag
	uv run --locked ruff format --check aag
	uv run --locked ruff check examples/minimal redteam tools/evalsreport tools/evalsmatrix
	uv run --locked ruff format --check examples/minimal redteam tools/evalsreport tools/evalsmatrix

agents-types:
	uv run --locked mypy
	uv run --locked mypy examples/minimal/standalone.py
	uv run --locked python examples/minimal/standalone.py

agents-imports:
	uv run --locked lint-imports

agents-words:
	scripts/check-core-words.sh core aag

agents-test:
	uv run --locked pytest aag -q

##@ Red team and evals
# redteam-dry grades a scripted model that complies with every attack; no key, no Node, no Docker.
redteam-dry:  ## red team graded on a scripted model that complies with every attack (no key)
	uv run --locked pytest redteam/tests -q

# redteam runs the seeded injection cases on a live model through `claude -p` (never in CI, never an API
# key). MODEL=claude-cli, REPEATS=3; CASES=support/<id> (a promptfoo filter) runs a subset, 1 repeat is
# REPEATS=1. Needs Node and Docker.
redteam:  ## seeded injection cases on a live model through claude -p
	MODEL="$(MODEL)" REPEATS="$(REPEATS)" CASES="$(CASES)" scripts/redteam.sh

# evals-live runs the cases a model decides on a live model through `claude -p` (never in CI, never an
# API key) and writes evals/results/<date>-<example>-<agent>.json, one file per agent; REPEATS runs per
# case, default 5. Then `make evals-report` rewrites EVALS.md, the README numbers and patterns.json.
REPEATS ?= 5
EVAL_DATE := $(shell date -u +%Y-%m-%d)
evals-live:  ## live evals through claude -p, one results file per agent
	@rc=0; for dir in $(AGENT_DIRS_LIVE); do \
		example=$$(echo $$dir | cut -d/ -f2); agent=$$(basename $$dir); \
		uv run --locked python -m aag eval $$dir --live --repeats $(REPEATS) \
			--json evals/results/$(EVAL_DATE)-$$example-$$agent.json || rc=$$?; \
	done; exit $$rc

# evals-patterns runs every with arm and every without arm of evals/matrix.yaml on a live model (never in
# CI, never in verify), one file per arm. REPEATS overrides the matrix (default 5; ops_brief 10); PATTERN=<id>
# runs only that pattern's without arm (WITH=1 also reruns the agent's full with arm, which is never partial). DRY=1 prints the planned runs and the estimated `claude -p` calls and runs nothing.
evals-patterns:  ## live with/without runs of every pattern (DRY=1 prints the plan)
	uv run --locked python -m tools.evalsmatrix --date $(EVAL_DATE) $(if $(DRY),--dry-run) \
		$(if $(filter command% environment%,$(origin REPEATS)),--repeats $(REPEATS)) \
		$(if $(PATTERN),--pattern $(PATTERN)) $(if $(WITH),--with)

evals-report:  ## rewrite EVALS.md, the README numbers and patterns.json from the results
	uv run --locked python -m tools.evalsreport

evals-report-check:  ## fail when those files differ from the results
	uv run --locked python -m tools.evalsreport --check

# walk prints one pattern's case without and with the pattern, one line per trace record (keyless).
# LIVE=1 uses the live CLI model AAG_MODEL names; walk-record rewrites the unit's recorded traces.
WALK_PATTERNS := parallelization memory prompt_chain retrieval reflection reasoning resource_aware planning agent_loop orchestrator_workers
##@ Maintenance
walk:  ## print one pattern case without and with the pattern (P=<pattern id>)
	@test -n "$(P)" || { echo "usage: make walk P=<pattern id> (one of: $(WALK_PATTERNS))" >&2; exit 2; }
	uv run --locked python -m aag walk --unit docs/learn/units/$(P).json $(if $(LIVE),--live)

walks: agents-check  ## walk every pattern
	@for p in $(WALK_PATTERNS); do $(MAKE) --no-print-directory walk P=$$p || exit $$?; done

walk-record:
	@test -n "$(P)" || { echo "usage: make walk-record P=<pattern id>" >&2; exit 2; }
	uv run --locked python -m aag walk --unit docs/learn/units/$(P).json --write

##@ Red team and evals
agents-evals:  ## scripted evals of every example agent
	@for dir in $(AGENT_DIRS); do uv run --locked python -m aag eval $$dir || exit $$?; done

##@ Checks
learn:  ## check the learning page is current and its tests pass
	go run ./tools/learnpage -check
	node --test 'docs/learn/src/*.test.js'

console:
	node --test 'console/static/*.test.js'

##@ Maintenance
learn-build:  ## regenerate docs/learn/index.html
	go run ./tools/learnpage

OUT ?= ../agentic-engineering/data/aag
DENY ?= ../agent-approval-gate-notes/leak-words.txt
learn-export:  ## write the public learning bundle to OUT (default ../agentic-engineering/data/aag); VIDEO=<mp4> adds the demo video and captions
	@test -d $(OUT) || { echo "learn-export: $(OUT) does not exist; set OUT to the hub data/aag directory" >&2; exit 1; }
	go run ./tools/learnpage -export $(OUT) -deny $(DENY) -commit $$(git rev-parse HEAD) $(if $(VIDEO),-video $(VIDEO))

##@ Checks
check-install:  ## check the agent kit installs from a clean directory
	scripts/check-install.sh

# lessons-walk drafts cases and rules from the delivery fixture ledger and diffs them with the committed golden;
# lessons-golden rewrites the golden.
lessons-walk:
	@out=$$(mktemp -d) && \
	uv run --locked python -m aag lessons --ledger examples/delivery/lessons/fixture-ledger.json \
		--agent-dir examples/delivery/agents/order_exceptions --out $$out >/dev/null && \
	diff -r examples/delivery/lessons/golden $$out; rc=$$?; rm -rf $$out; exit $$rc

##@ Maintenance
lessons-golden:  ## rewrite the lessons golden files
	uv run --locked python -m aag lessons --ledger examples/delivery/lessons/fixture-ledger.json \
		--agent-dir examples/delivery/agents/order_exceptions --out examples/delivery/lessons/golden --force >/dev/null

# help lists the targets that carry a trailing "## description", grouped under their "##@ Heading".
help:  ## list the targets
	@awk 'BEGIN {FS = ":.*## "} \
		/^##@ / {h = substr($$0, 5); if (!(h in seen)) {seen[h] = 1; order[++n] = h}} \
		/^[a-zA-Z0-9_-]+:.*## / {text[h] = text[h] sprintf("  %-20s %s\n", $$1, $$2)} \
		END {for (i = 1; i <= n; i++) printf "\n%s\n%s", order[i], text[order[i]]}' $(MAKEFILE_LIST)
