.PHONY: policy-recall lessons-walk lessons-golden walk walks walk-record redteam redteam-dry agents-sync agents-lint agents-types agents-imports agents-words agents-test agents-evals agents-check demo-agent demo-delivery demo-brief demo-support demo-a2a demo-trace verify-db demo-api demo-console console-show console db-up db-down verify fmt-check vet cyclo imports words test learn learn-build check-install evals-live evals-patterns evals-report evals-report-check

AGENT_DIRS := examples/minimal/agents/widget_reset examples/delivery/agents/order_exceptions examples/delivery/agents/ops_brief examples/support/agents/ticket_triage
AGENT_DIRS_LIVE := examples/delivery/agents/order_exceptions examples/delivery/agents/ops_brief examples/support/agents/ticket_triage

verify: fmt-check vet cyclo imports words learn console test agents-check walks lessons-walk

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

test:
	go test -race ./...
	@if [ -z "$$AAG_TEST_DATABASE_URL" ]; then echo "NOTE: Postgres tests skipped (AAG_TEST_DATABASE_URL unset); run make verify-db for the full check" >&2; fi

# policy-recall prints recall@3 of the refund policy search per query group; it also runs in test.
policy-recall:
	go test ./examples/support -run TestPolicyRecallAt3 -v

DB_URL := postgres://aag:aag@127.0.0.1:55432/aag?sslmode=disable

db-up:
	docker rm -f aag-test-db >/dev/null 2>&1 || true
	docker run -d --name aag-test-db -e POSTGRES_USER=aag -e POSTGRES_PASSWORD=aag -e POSTGRES_DB=aag \
		-p 127.0.0.1:55432:5432 postgres:17-alpine
	@n=0; until docker exec aag-test-db pg_isready -U aag -d aag -h 127.0.0.1 >/dev/null 2>&1; do \
		n=$$((n+1)); if [ $$n -ge 60 ]; then echo "aag-test-db not ready after 60 s" >&2; docker logs aag-test-db >&2; exit 1; fi; \
		sleep 1; done

db-down:
	docker rm -f aag-test-db

# verify-db is the full check: the Postgres tests run, and the container goes either way.
verify-db: db-up
	AAG_TEST_DATABASE_URL='$(DB_URL)' $(MAKE) verify; rc=$$?; $(MAKE) db-down; exit $$rc

# demo-api walks the API against a live dev server and a throwaway database; the container goes either way.
demo-api: db-up
	AAG_DATABASE_URL='$(DB_URL)' scripts/walk-api.sh; rc=$$?; $(MAKE) db-down; exit $$rc

# demo-console drives the console in a headless Chrome against a live dev server and a throwaway database; the container goes either way.
demo-console: db-up
	AAG_DATABASE_URL='$(DB_URL)' scripts/demo-console.sh; rc=$$?; $(MAKE) db-down; exit $$rc

# console-show: three refund proposals wait, two on one partner order; the click script is printed (Ctrl-C stops it). CHECK=1 does the clicks over the API; SHOT=path.png writes a screenshot of the refusal.
console-show: ## Presentation run: a refund is refused because the order changed after the proposal
	scripts/console-show.sh

# demo-agent runs the dev agent against a live dev server and a throwaway database; the container goes either way.
demo-agent: db-up
	AAG_DATABASE_URL='$(DB_URL)' scripts/demo-agent.sh; rc=$$?; $(MAKE) db-down; exit $$rc

demo-delivery:
	scripts/demo-delivery.sh

# demo-brief runs the daily brief worker on a 60 s period (about two minutes); demo-delivery leaves it out so it stays quick.
demo-brief:
	scripts/demo-brief.sh

demo-support:
	scripts/demo-support.sh

# demo-a2a walks an outside partner's agent through the support server's A2A inbox, then runs the red team against it.
demo-a2a:
	scripts/walk-a2a.sh

# demo-trace asserts in Jaeger that one proposal shows as two joined traces; KEEP=1 leaves the stack up, SHOT=1 writes docs/img/trace-proposal.png.
demo-trace:
	scripts/demo-trace.sh

agents-check: agents-sync agents-lint agents-types agents-imports agents-words agents-test agents-evals evals-report-check redteam-dry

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

# redteam-dry grades a scripted model that complies with every attack; no key, no Node, no Docker.
redteam-dry:
	uv run --locked pytest redteam/tests -q

# redteam runs the seeded injection cases on a live model through `claude -p` (never in CI, never an API
# key). MODEL=claude-cli, REPEATS=3; CASES=support/<id> (a promptfoo filter) runs a subset, 1 repeat is
# REPEATS=1. Needs Node and Docker.
redteam:
	MODEL="$(MODEL)" REPEATS="$(REPEATS)" CASES="$(CASES)" scripts/redteam.sh

# evals-live runs the cases a model decides on a live model through `claude -p` (never in CI, never an
# API key) and writes evals/results/<date>-<example>-<agent>.json, one file per agent; REPEATS runs per
# case, default 5. Then `make evals-report` rewrites EVALS.md, the README numbers and patterns.json.
REPEATS ?= 5
EVAL_DATE := $(shell date -u +%Y-%m-%d)
evals-live:
	@rc=0; for dir in $(AGENT_DIRS_LIVE); do \
		example=$$(echo $$dir | cut -d/ -f2); agent=$$(basename $$dir); \
		uv run --locked python -m aag eval $$dir --live --repeats $(REPEATS) \
			--json evals/results/$(EVAL_DATE)-$$example-$$agent.json || rc=$$?; \
	done; exit $$rc

# evals-patterns runs every with arm and every without arm of evals/matrix.yaml on a live model (never in
# CI, never in verify), one file per arm. REPEATS overrides the matrix (default 5; ops_brief 10); PATTERN=<id>
# runs only that pattern's without arm (WITH=1 also reruns the agent's full with arm, which is never partial). DRY=1 prints the planned runs and the estimated `claude -p` calls and runs nothing.
evals-patterns:
	uv run --locked python -m tools.evalsmatrix --date $(EVAL_DATE) $(if $(DRY),--dry-run) \
		$(if $(filter command% environment%,$(origin REPEATS)),--repeats $(REPEATS)) \
		$(if $(PATTERN),--pattern $(PATTERN)) $(if $(WITH),--with)

evals-report:
	uv run --locked python -m tools.evalsreport

evals-report-check:
	uv run --locked python -m tools.evalsreport --check

# walk prints one pattern's case without and with the pattern, one line per trace record (keyless).
# LIVE=1 uses the live CLI model AAG_MODEL names; walk-record rewrites the unit's recorded traces.
WALK_PATTERNS := parallelization memory prompt_chain retrieval reflection reasoning resource_aware planning agent_loop orchestrator_workers
walk:
	@test -n "$(P)" || { echo "usage: make walk P=<pattern id> (one of: $(WALK_PATTERNS))" >&2; exit 2; }
	uv run --locked python -m aag walk --unit docs/learn/units/$(P).json $(if $(LIVE),--live)

walks: agents-check
	@for p in $(WALK_PATTERNS); do $(MAKE) --no-print-directory walk P=$$p || exit $$?; done

walk-record:
	@test -n "$(P)" || { echo "usage: make walk-record P=<pattern id>" >&2; exit 2; }
	uv run --locked python -m aag walk --unit docs/learn/units/$(P).json --write

agents-evals:
	@for dir in $(AGENT_DIRS); do uv run --locked python -m aag eval $$dir || exit $$?; done

learn:
	go run ./tools/learnpage -check
	node --test docs/learn/src/

console:
	node --test console/static/

learn-build:
	go run ./tools/learnpage

check-install:
	scripts/check-install.sh

# lessons-walk drafts cases and rules from the delivery fixture ledger and diffs them with the committed golden;
# lessons-golden rewrites the golden.
lessons-walk:
	@out=$$(mktemp -d) && \
	uv run --locked python -m aag lessons --ledger examples/delivery/lessons/fixture-ledger.json \
		--agent-dir examples/delivery/agents/order_exceptions --out $$out >/dev/null && \
	diff -r examples/delivery/lessons/golden $$out; rc=$$?; rm -rf $$out; exit $$rc

lessons-golden:
	uv run --locked python -m aag lessons --ledger examples/delivery/lessons/fixture-ledger.json \
		--agent-dir examples/delivery/agents/order_exceptions --out examples/delivery/lessons/golden --force >/dev/null
