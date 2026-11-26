#!/bin/sh
# The agent demo: creates its own database next to the one in AAG_DATABASE_URL (as walk-api.sh
# does) and drops it on exit. It starts aag-dev on a free loopback port and runs the dev agent once
# (`python -m aag work --once`) with the scripted answers in examples/minimal/agents/widget_reset/scripted/demo.yaml
# (LIVE=1 uses LIVE_MODEL or claude-cli; never in CI). The agent claims a stuck widget's task, reads the
# widget and proposes a reset; the script checks the proposal is pending, approves it over HTTP as
# the person, checks it ran and the task finished "proposed", and prints the trace as numbered steps.
# Exits non-zero on any mismatch and stops the server either way.
set -eu

: "${AAG_DATABASE_URL:?set AAG_DATABASE_URL to the Postgres URL}"
root=$(cd "$(dirname "$0")/.." && pwd)
tokens="$root/cmd/aag-dev/tokens.dev.json"
agent_dir="$root/examples/minimal/agents/widget_reset"
container=${AAG_DB_CONTAINER:-aag-test-db}
run_id=$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')
db="aag_agent_$run_id"
tmp=$(mktemp -d)
pid=""
created=""

psql_admin() { # sql
	docker exec "$container" psql -v ON_ERROR_STOP=1 -q -U aag -d postgres -c "$1" >/dev/null
}

psql_one() { # sql -> the first column of the first row, run in the demo database
	docker exec "$container" psql -v ON_ERROR_STOP=1 -qtAX -U aag -d "$db" -c "$1"
}

cleanup() {
	if [ -n "$pid" ]; then
		kill "$pid" 2>/dev/null || true
		wait "$pid" 2>/dev/null || true
	fi
	if [ -n "$created" ]; then
		psql_admin "DROP DATABASE IF EXISTS $db WITH (FORCE)" || echo "could not drop $db" >&2
	fi
	rm -rf "$tmp"
}
trap cleanup EXIT INT TERM

fail() {
	echo "FAIL: $*" >&2
	[ -f "$tmp/server.log" ] && sed 's/^/server: /' "$tmp/server.log" >&2
	exit 1
}

expect() { # name got want
	[ "$2" = "$3" ] || fail "$1: got '$2', want '$3'"
	echo "   ok: $1 = $3"
}

agent_token=$(jq -r '.tokens[] | select(.role=="agent") | .token' "$tokens" | head -n 1)
person_token=$(jq -r '.tokens[] | select(.role=="person") | .token' "$tokens" | head -n 1)

echo "building aag-dev"
(cd "$root" && go build -o "$tmp/aag-dev" ./cmd/aag-dev)
(cd "$root" && uv sync --locked >/dev/null)

echo "creating database $db in $container"
psql_admin "CREATE DATABASE $db"
created=1
base_url=${AAG_DATABASE_URL%%\?*}
demo_url="${base_url%/*}/$db${AAG_DATABASE_URL#"$base_url"}"

AAG_DATABASE_URL="$demo_url" AAG_DEV_TOKENS="$tokens" AAG_ADDR=127.0.0.1:0 "$tmp/aag-dev" >"$tmp/server.log" 2>&1 &
pid=$!
n=0
until grep -q 'listening on' "$tmp/server.log" 2>/dev/null; do
	kill -0 "$pid" 2>/dev/null || fail "aag-dev exited early"
	n=$((n + 1))
	[ "$n" -lt 100 ] || fail "aag-dev did not start in 10 s"
	sleep 0.1
done
addr=$(sed -n 's/.*listening on //p' "$tmp/server.log" | head -n 1)
base="http://$addr"
echo "aag-dev on $base"

http() { # method path token [body] -> prints the status; the body is in $tmp/body
	curl -s -o "$tmp/body" -w '%{http_code}' -X "$1" -H "Authorization: Bearer $3" -d "${4:-}" "$base$2"
}

if [ "${LIVE:-}" = "1" ]; then
	model=${LIVE_MODEL:-claude-cli}
else
	model="scripted:$agent_dir/scripted/demo.yaml"
fi

echo "step 1: the agent works one task ($model)"
(cd "$root" && AAG_URL="$base/mcp" AAG_TOKEN="$agent_token" AAG_MODEL="$model" \
	uv run --locked python -m aag work --spec "$agent_dir/spec.yaml" --once --trace-dir "$tmp/trace") ||
	fail "the agent exited non-zero"
trace=$(ls "$tmp"/trace/*.jsonl 2>/dev/null | head -n 1)
[ -n "$trace" ] || fail "the agent wrote no trace"
expect "outcome record" "$(jq -rs '.[-1] | .kind + " " + .outcome' "$trace")" "outcome proposed"

echo "step 2: the proposal is pending"
expect "GET pending" "$(http GET "/v1/interventions?status=pending_approval" "$person_token")" 200
expect "pending count" "$(jq 'length' "$tmp/body")" 1
id=$(jq -r '.[0].id' "$tmp/body")
expect "proposed kind" "$(jq -r '.[0].kind' "$tmp/body")" reset
expect "expected state" "$(jq -r '.[0].expect.state' "$tmp/body")" on
expect "proposed by" "$(jq -r '.[0].proposed_by' "$tmp/body")" a1

echo "step 3: the person approves"
expect "approve" "$(http POST "/v1/interventions/$id/approve" "$person_token" '{"note":"go ahead"}')" 200
expect "approved status" "$(jq -r .status "$tmp/body")" executed

echo "step 4: the task finished proposed"
expect "task outcome" "$(psql_one "SELECT outcome FROM tasks")" proposed

echo "the trace, step by step"
jq -r '"  \(.n). \(.mark // "")\(if .mark == "" then "" else " " end)\(.actor) \(.name) [\(.status)] \(.output[0:90] | gsub("\n"; " "))"' "$trace"

echo "demo ok"
