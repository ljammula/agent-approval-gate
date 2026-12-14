#!/usr/bin/env bash
# The one gate for this repo. The agent runs it before it finishes; the ticket-to-pr runner runs it
# before opening a PR. It wraps the repo's own `make verify` (Go, the Python agent kit, the learning
# page and console tests, walks) with Postgres, then audits the Python dependencies.
# Uses no secrets: live evals and the red team (`claude -p`) stay out of it.
set -euo pipefail
cd "$(dirname "$0")/.."
step() { printf '\n== %s\n' "$1"; }

step "make verify (with Postgres)"
if [ -n "${AAG_TEST_DATABASE_URL:-}" ]; then
  make verify                                   # a database was given
elif command -v getent >/dev/null && getent hosts db >/dev/null; then
  # The runner's box: .ticket-to-pr/compose.yml runs Postgres as host "db" on the box's network.
  AAG_TEST_DATABASE_URL='postgres://aag:aag@db:5432/aag?sslmode=disable' make verify
elif docker info >/dev/null 2>&1; then
  make verify-db                                # a laptop with Docker: a throwaway Postgres
else
  echo "no Postgres and no Docker: cannot run the database tests" >&2; exit 1
fi

step "pip-audit (locked Python dependencies)"
reqs="$(mktemp)"
uv export --locked --all-extras --all-groups --no-hashes --no-emit-project --format requirements-txt > "$reqs"
uvx pip-audit -r "$reqs" --no-deps --disable-pip --progress-spinner off
rm -f "$reqs"

echo; echo "ALL CHECKS PASSED"
