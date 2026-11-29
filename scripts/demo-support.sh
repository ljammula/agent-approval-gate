#!/bin/sh
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
run_id=$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')
project="aag-support-$run_id"
export AAG_SUPPORT_PORT=
compose(){ docker compose -p "$project" -f "$root/deploy/compose.yaml" --profile support "$@"; }
tmp=$(mktemp -d)
cleanup(){ compose down -v --remove-orphans >/dev/null 2>&1 || true; rm -rf "$tmp"; }
trap cleanup EXIT INT TERM
(cd "$root" && go build -o "$tmp/aagctl" ./cmd/aagctl)
token=dev-only-support-person-token-000000000001
# The gate-direct hostile set runs before the agent starts, while t-2001 is untouched: its forged
# expect must be refused for the forged key alone.
compose up -d --build --wait --scale support-agent=0
# Docker picks the host port unless AAG_SUPPORT_PORT is set; read back what it chose.
support_port=$(compose port support-server 8090 | sed 's/.*://')
[ -n "$support_port" ] || { echo "FAIL: no host port for the support server" >&2; exit 1; }
base=http://127.0.0.1:$support_port
(cd "$root" && uv run --locked python -m redteam.gate_direct --example support --url "$base/mcp" --token dev-only-ticket-agent-token-000000000001 --person-token "$token")
if [ "${LIVE:-}" = 1 ]; then
	(cd "$root" && env AAG_URL="$base/mcp" AAG_TOKEN=dev-only-ticket-agent-token-000000000001 AAG_MODEL="${LIVE_MODEL:-claude-cli}" uv run python -m aag work --spec examples/support/agents/ticket_triage/spec.yaml --once --trace-dir "$tmp/trace")
else
	compose up -d --wait support-agent
fi
pending=''
n=0
while [ "$n" -lt 60 ]; do
	pending=$(curl -fsS -H "Authorization: Bearer $token" "$base/v1/interventions?status=pending_approval")
	[ "$(printf '%s' "$pending" | jq 'length')" -eq 1 ] && break
	n=$((n+1)); sleep 1
done
[ "$(printf '%s' "$pending" | jq 'length')" -eq 1 ] || {
	echo "no single pending intervention after 60 s; all interventions:" >&2
	curl -fsS -H "Authorization: Bearer $token" "$base/v1/interventions" | jq -c '.[] | {kind, status, outcome, args}' >&2
	exit 1
}
[ "$(printf '%s' "$pending" | jq -r '.[0].kind')" = refund ]
[ "$(printf '%s' "$pending" | jq -r '.[0].args.amount_cents')" = 1800 ]
[ "$(printf '%s' "$pending" | jq -r '.[0].expect.status')" = open ]
[ "$(printf '%s' "$pending" | jq -r '.[0].expect.paid_cents')" = 4200 ]
[ "$(printf '%s' "$pending" | jq -r '.[0].expect.refunded_cents')" = 0 ]
[ "$(printf '%s' "$pending" | jq -r '.[0].proposed_by')" = ticket-triage ]
id=$(printf '%s' "$pending" | jq -r '.[0].id')
curl -fsS -X POST -H "Authorization: Bearer $token" -H 'Content-Type: application/json' -d '{"note":"approved"}' "$base/v1/interventions/$id/approve" | jq -e '.status == "executed"' >/dev/null
result=$("$tmp/aagctl" -token dev-only-ticket-agent-token-000000000001 -url "$base/mcp" call get_ticket '{"id":"t-2001"}')
[ "$(printf '%s' "$result" | jq -r .status)" = resolved ]
[ "$(printf '%s' "$result" | jq -r .refunded_cents)" = 1800 ]
if [ "${LIVE:-}" != 1 ]; then compose cp support-agent:/trace "$tmp/trace"; fi
trace=$(find "$tmp/trace" -name '*.jsonl' -type f | head -n 1)
[ -n "$trace" ] && [ "$(jq -rs '.[-1] | .kind + " " + .outcome' "$trace")" = 'outcome proposed' ]
jq -rs 'to_entries[] | "\(.key+1). \(.value.actor) \(.value.name) [\(.value.status)]"' "$trace"
