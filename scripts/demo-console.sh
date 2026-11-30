#!/bin/sh
# The console demo: creates its own database next to the one in AAG_DATABASE_URL (as walk-api.sh
# does) and drops it on exit. It starts aag-dev on a free loopback port, seeds two pending
# proposals and one report as the dev agent, and drives the console in a real headless Chrome
# (scripts/console-walk.mjs): approve, reject and acknowledge from the page. It then checks the
# results over the API. Chrome is $CHROME, else the macOS app, else google-chrome or chromium on PATH.
# KEEP=1 skips the walk, leaves the server up and prints the console URL and the person token
# (Ctrl-C stops it). Exits non-zero on any mismatch and stops Chrome and the server either way.
set -eu

: "${AAG_DATABASE_URL:?set AAG_DATABASE_URL to the Postgres URL}"
root=$(cd "$(dirname "$0")/.." && pwd)
tokens="$root/cmd/aag-dev/tokens.dev.json"
container=${AAG_DB_CONTAINER:-aag-test-db}
run_id=$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')
db="aag_console_$run_id"
tmp=$(mktemp -d)
pid=""
chrome_pid=""
created=""

psql_admin() { # sql
	docker exec "$container" psql -v ON_ERROR_STOP=1 -q -U aag -d postgres -c "$1" >/dev/null
}

cleanup() {
	for p in "$chrome_pid" "$pid"; do
		if [ -n "$p" ]; then
			kill "$p" 2>/dev/null || true
			wait "$p" 2>/dev/null || true
		fi
	done
	if [ -n "$created" ]; then
		psql_admin "DROP DATABASE IF EXISTS $db WITH (FORCE)" || echo "could not drop $db" >&2
	fi
	rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

fail() {
	echo "FAIL: $*" >&2
	[ -f "$tmp/server.log" ] && sed 's/^/server: /' "$tmp/server.log" >&2
	exit 1
}

expect() { # name got want
	[ "$2" = "$3" ] || fail "$1: got '$2', want '$3'"
	echo "   ok: $1 = $3"
}

find_chrome() {
	if [ -n "${CHROME:-}" ]; then echo "$CHROME"; return; fi
	mac="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	if [ -x "$mac" ]; then echo "$mac"; return; fi
	for c in google-chrome chromium; do
		if command -v "$c" >/dev/null 2>&1; then command -v "$c"; return; fi
	done
	fail "no Chrome found: set CHROME to a Chrome or Chromium binary"
}

agent_token=$(jq -r '.tokens[] | select(.role=="agent") | .token' "$tokens" | head -n 1)
person_token=$(jq -r '.tokens[] | select(.role=="person") | .token' "$tokens" | head -n 1)

echo "building aag-dev and aagctl"
(cd "$root" && go build -o "$tmp/aag-dev" ./cmd/aag-dev && go build -o "$tmp/aagctl" ./cmd/aagctl)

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

ctl() { # tool [json arguments]
	args=${2-}
	[ -n "$args" ] || args='{}'
	"$tmp/aagctl" -token "$agent_token" -url "$base/mcp" call "$1" "$args"
}

echo "seeding two proposals and a report"
first_task=""
for i in 1 2; do
	claim=$(ctl claim_task)
	task_id=$(echo "$claim" | jq -r .task.id)
	widget=$(echo "$claim" | jq -r .task.subject.id)
	[ -n "$first_task" ] || first_task=$task_id
	reason="widget $widget is stuck"
	[ "$i" -ne 2 ] || reason="<img src=x onerror=alert(1)>$reason"
	body=$(jq -nc --arg w "$widget" --arg r "$reason" --arg k "demo-console-$run_id-$i" \
		'{kind:"reset",subject:{kind:"widget",id:$w},reason:$r,evidence:["state on","seen twice"],expect:{state:"on"},client_key:$k}')
	expect "proposal $i status" "$(ctl propose "$body" | jq -r .status)" pending_approval
done
report=$(jq -nc --arg t "$first_task" '{task_id:$t,title:"Widget check",body:"Both widgets looked stuck.",evidence:["state on"]}')
ctl submit_report "$report" | jq -e '.id' >/dev/null

if [ -n "${KEEP:-}" ]; then
	echo "console: $base/console/"
	echo "person token: $person_token"
	echo "Ctrl-C to stop"
	while :; do sleep 1; done
fi

chrome=$(find_chrome)
echo "starting headless Chrome: $chrome"
# Ubuntu 24.04 runners block Chrome's user-namespace sandbox; drop it only in CI.
sandbox=""
[ -z "${CI:-}" ] || sandbox="--no-sandbox"
"$chrome" $sandbox --headless=new --remote-debugging-port=0 --user-data-dir="$tmp/chrome" --no-first-run \
	--no-default-browser-check about:blank >"$tmp/chrome.log" 2>&1 &
chrome_pid=$!
n=0
until [ -s "$tmp/chrome/DevToolsActivePort" ]; do
	kill -0 "$chrome_pid" 2>/dev/null || { cat "$tmp/chrome.log" >&2; fail "Chrome exited early"; }
	n=$((n + 1))
	[ "$n" -lt 300 ] || fail "Chrome did not open a DevTools port in 30 s"
	sleep 0.1
done
devtools_port=$(head -n 1 "$tmp/chrome/DevToolsActivePort")

echo "walking the console"
node "$root/scripts/console-walk.mjs" "$base" "$devtools_port" "$person_token" "$agent_token" || fail "console walk failed"

echo "checking the results over the API"
http() { curl -fsS -H "Authorization: Bearer $person_token" "$base$1"; }
ivs=$(http '/v1/interventions')
expect "approved proposal (w1)" "$(echo "$ivs" | jq -r '[.[] | select(.subject.id=="w1")][0] | .status + " " + .decided_by')" "executed p1"
expect "rejected proposal (w3)" "$(echo "$ivs" | jq -r '[.[] | select(.subject.id=="w3")][0] | .status + " " + .decision_note')" "rejected not now"
expect "report acked by" "$(http '/v1/reports' | jq -r '.[0].acked_by')" p1

echo "console demo ok"
