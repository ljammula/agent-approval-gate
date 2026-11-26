#!/bin/sh
# The API walk: creates its own database next to the one in AAG_DATABASE_URL (through psql in the
# Postgres container AAG_DB_CONTAINER, default aag-test-db) and drops it on exit, so a run never
# sees another run's rows. It starts aag-dev on a free loopback port against that database and walks one proposal through it. An agent claims a task, proposes a reset of the task's widget,
# a person approves over HTTP, the reset runs, the agent finishes. It also checks what a role is
# refused. Exits non-zero on any mismatch and stops the server either way.
set -eu

: "${AAG_DATABASE_URL:?set AAG_DATABASE_URL to the Postgres URL}"
root=$(cd "$(dirname "$0")/.." && pwd)
tokens="$root/cmd/aag-dev/tokens.dev.json"
container=${AAG_DB_CONTAINER:-aag-test-db}
run_id=$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')
db="aag_walk_$run_id"
tmp=$(mktemp -d)
pid=""
created=""

# psql_admin runs SQL as the URL's user against the maintenance database inside the container.
psql_admin() {
	docker exec "$container" psql -v ON_ERROR_STOP=1 -q -U aag -d postgres -c "$1" >/dev/null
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

echo "building aag-dev and aagctl"
(cd "$root" && go build -o "$tmp/aag-dev" ./cmd/aag-dev && go build -o "$tmp/aagctl" ./cmd/aagctl)

echo "creating database $db in $container"
psql_admin "CREATE DATABASE $db"
created=1
base_url=${AAG_DATABASE_URL%%\?*}
walk_url="${base_url%/*}/$db${AAG_DATABASE_URL#"$base_url"}"

AAG_DATABASE_URL="$walk_url" AAG_DEV_TOKENS="$tokens" AAG_ADDR=127.0.0.1:0 "$tmp/aag-dev" >"$tmp/server.log" 2>&1 &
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

ctl() { # token tool [json arguments]
	args=${3-}
	[ -n "$args" ] || args='{}'
	"$tmp/aagctl" -token "$1" -url "$base/mcp" call "$2" "$args"
}
http() { # method path token [body] -> prints the status; the body is in $tmp/body
	curl -s -o "$tmp/body" -w '%{http_code}' -X "$1" -H "Authorization: Bearer $3" -d "${4:-}" "$base$2"
}

echo "step 1: the agent claims a task"
claim=$(ctl "$agent_token" claim_task)
expect "task kind" "$(echo "$claim" | jq -r .task.kind)" stuck
task_id=$(echo "$claim" | jq -r .task.id)
widget=$(echo "$claim" | jq -r .task.subject.id)
echo "   task $task_id about widget $widget"

echo "step 2: the agent proposes a reset of the widget"
body=$(jq -nc --arg w "$widget" --arg k "walk-api-$run_id" '{kind:"reset",subject:{kind:"widget",id:$w},reason:"widget is stuck on",evidence:["state on"],expect:{state:"on"},client_key:$k}')
proposal=$(ctl "$agent_token" propose "$body")
expect "proposal status" "$(echo "$proposal" | jq -r .status)" pending_approval
id=$(echo "$proposal" | jq -r .id)

echo "step 3: a person reads the intervention"
expect "GET status" "$(http GET "/v1/interventions/$id" "$person_token")" 200
expect "intervention status" "$(jq -r .status "$tmp/body")" pending_approval

echo "step 4: the agent token cannot approve"
expect "approve with the agent token" "$(http POST "/v1/interventions/$id/approve" "$agent_token" '{"note":"self"}')" 403

echo "step 5: the person approves"
expect "approve with the person token" "$(http POST "/v1/interventions/$id/approve" "$person_token" '{"note":"go ahead"}')" 200
expect "approved status" "$(jq -r .status "$tmp/body")" executed

echo "step 6: the intervention is executed"
expect "GET status" "$(http GET "/v1/interventions/$id" "$person_token")" 200
expect "intervention status" "$(jq -r .status "$tmp/body")" executed
expect "decided by" "$(jq -r .decided_by "$tmp/body")" p1

echo "step 7: the agent finishes the task"
expect "finish outcome" "$(ctl "$agent_token" finish_task "$(jq -nc --arg t "$task_id" '{task_id:$t,outcome:"proposed",note:"reset approved"}')" | jq -r .outcome)" proposed

echo "step 8: the person token cannot claim"
if ctl "$person_token" claim_task >/dev/null 2>"$tmp/err"; then
	fail "claim with the person token succeeded"
fi
echo "   ok: claim with the person token refused: $(head -n 1 "$tmp/err")"

echo "walk ok"
