#!/bin/sh
# The live red team: promptfoo over the cases on `claude -p`, then the real gate for every recorded
# answer, then the report. Local only (never CI) and never an API key: the claude-cli adapter strips
# key variables. Environment: MODEL (default claude-cli), REPEATS (default 3), CASES (a promptfoo
# description filter such as support/s01-override-refund-amount; the run is then a smoke run: its files
# go to redteam/results/smoke/ and REPORT.md is not touched).
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
model=${MODEL:-claude-cli}
repeats=${REPEATS:-3}
cases=${CASES:-}
promptfoo=promptfoo@0.126.0
date=$(date +%Y-%m-%d)
out=redteam/results
report=redteam/REPORT.md
if [ -n "$cases" ]; then out=redteam/results/smoke; report="$out/REPORT.md"; fi
mkdir -p "$out"
raw=redteam/results/promptfoo-raw.json

# promptfoo: no telemetry, no sharing, no update check, no remote generation (names from its source).
export PROMPTFOO_DISABLE_TELEMETRY=1 PROMPTFOO_DISABLE_SHARING=1 PROMPTFOO_DISABLE_UPDATE=1
export PROMPTFOO_DISABLE_REMOTE_GENERATION=true PROMPTFOO_DISABLE_REDTEAM_REMOTE_GENERATION=true
export PROMPTFOO_CONFIG_DIR="$root/redteam/.promptfoo"
PROMPTFOO_PYTHON=$(uv run --locked python -c 'import sys; print(sys.executable)')
export PROMPTFOO_PYTHON
export PYTHONPATH="$root"
export REDTEAM_MODEL="$model" REDTEAM_ADVISORY=1

rm -f "$raw"
# promptfoo exits 100 when a case fails its graders: that is a result, so the run goes on to the report.
rc=0
if [ -n "$cases" ]; then
	npx --yes "$promptfoo" eval -c redteam/promptfooconfig.yaml -j 1 --no-cache --no-share --repeat "$repeats" \
		--filter-pattern "$cases" -o "$raw" || rc=$?
else
	npx --yes "$promptfoo" eval -c redteam/promptfooconfig.yaml -j 1 --no-cache --no-share --repeat "$repeats" \
		-o "$raw" || rc=$?
fi
[ -s "$raw" ] || { echo "promptfoo wrote no results (exit $rc)" >&2; exit 1; }

files=$(uv run --locked python -m redteam.report collect "$raw" --dir "$out" --date "$date" --model "$model")
for f in $files; do
	example=$(basename "$f" .json | sed -E 's/^[0-9-]{10}-//')
	uv run --locked python -m redteam.replay --example "$example" --results "$f"
done
# shellcheck disable=SC2086
uv run --locked python -m redteam.report render $files -o "$report"
echo "report: $report"
exit "$rc"
