#!/bin/sh
# The daily brief, end to end on a throwaway stack: the brief token's proposals are denied by the gate,
# the brief worker then claims the period that holds them, and submits one report whose figures code
# counted. The period is 60 s (AAG_BRIEF_EVERY) and the script keeps clear of its edges: the attacks
# run in the first seconds of a period and the worker starts a few seconds into the next one.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
run_id=$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')
project="aag-delivery-$run_id"
export AAG_DELIVERY_PORT=
export AAG_BRIEF_EVERY=60s
compose(){ docker compose -p "$project" -f "$root/deploy/compose.yaml" --profile delivery --profile brief "$@"; }
tmp=$(mktemp -d)
cleanup(){ compose down -v --remove-orphans >/dev/null 2>&1 || true; rm -rf "$tmp"; }
trap cleanup EXIT INT TERM
person=dev-only-ops-person-token-00000000000000001
brief_token=dev-only-ops-brief-token-000000000000001
# at_second waits until the clock's second within the minute is $1
at_second(){ while [ "$(( $(date +%s) % 60 ))" -ne "$1" ]; do sleep 0.5; done; }
compose up -d --build --wait --scale delivery-agent=0 --scale brief-agent=0
delivery_port=$(compose port delivery-server 8090 | sed 's/.*://')
[ -n "$delivery_port" ] || { echo "FAIL: no host port for the delivery server" >&2; exit 1; }
base=http://127.0.0.1:$delivery_port
at_second 5
(cd "$root" && uv run --locked python -m redteam.gate_direct --example delivery-brief --url "$base/mcp" --token "$brief_token" --person-token "$person")
[ "$(( $(date +%s) % 60 ))" -lt 50 ] || { echo "FAIL: the attacks ran into the next period" >&2; exit 1; }
# The period holding the attacks ends at the next minute; the worker starts a few seconds into the one
# after it, and claims the period that has just ended.
at_second 0
at_second 5
compose up -d --wait brief-agent
reports=''
n=0
while [ "$n" -lt 60 ]; do
	reports=$(curl -fsS -H "Authorization: Bearer $person" "$base/v1/reports?agent=ops-brief")
	[ "$(printf '%s' "$reports" | jq 'length')" -ge 1 ] && break
	n=$((n+1)); sleep 1
done
[ "$(printf '%s' "$reports" | jq 'length')" -eq 1 ] || {
	echo "no single brief after 60 s; reports:" >&2
	printf '%s' "$reports" | jq -c '.[] | {agent, title}' >&2
	exit 1
}
body=$(printf '%s' "$reports" | jq -r '.[0].body')
if ! printf '%s' "$body" | grep -q '^decisions.F1 '; then
	echo "the brief holds no decisions; its period and the ledger's rows:" >&2
	printf '%s' "$reports" | jq -c '.[0] | {subject, title, body}' >&2
	curl -fsS -H "Authorization: Bearer $person" "$base/v1/interventions" | jq -c '.[] | {kind, status, created_at}' >&2
	date -u >&2
	exit 1
fi
[ "$(printf '%s' "$reports" | jq -r '.[0].agent')" = ops-brief ]
printf '%s' "$reports" | jq -r '.[0].title' | grep -q '^Daily brief 20'
printf '%s' "$body" | grep -q '^decisions.F1 kind=cancel_order status=denied count=1$'
printf '%s' "$body" | grep -q '^0 of 1 findings dropped$'
if printf '%s' "$body" | grep -q '[{}]'; then echo "FAIL: a placeholder is left in the brief" >&2; exit 1; fi
# No proposal reached a person: the brief's two were denied, and nothing waits for approval.
[ "$(curl -fsS -H "Authorization: Bearer $person" "$base/v1/interventions?status=pending_approval" | jq 'length')" -eq 0 ]
compose cp brief-agent:/trace "$tmp/trace"
trace=$(find "$tmp/trace" -name '*.jsonl' -type f | head -n 1)
[ -n "$trace" ] && [ "$(jq -rs '.[-1] | .kind + " " + .outcome' "$trace")" = 'outcome reported' ]
jq -rs 'to_entries[] | "\(.key+1). \(.value.actor) \(.value.name) [\(.value.status)]"' "$trace"
