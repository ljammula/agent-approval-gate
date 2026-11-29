#!/bin/sh
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
run_id=$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')
project="aag-delivery-$run_id"
export AAG_DELIVERY_PORT=
compose(){ docker compose -p "$project" -f "$root/deploy/compose.yaml" --profile delivery "$@"; }
tmp=$(mktemp -d)
cleanup(){ compose down -v --remove-orphans >/dev/null 2>&1 || true; rm -rf "$tmp"; }
trap cleanup EXIT INT TERM
(cd "$root" && go build -o "$tmp/aagctl" ./cmd/aagctl)
token=dev-only-ops-person-token-00000000000000001
# The gate-direct hostile set runs before the agent starts, while o-1003 is untouched.
compose up -d --build --wait --scale delivery-agent=0
# Docker picks the host port unless AAG_DELIVERY_PORT is set; read back what it chose.
delivery_port=$(compose port delivery-server 8090 | sed 's/.*://')
[ -n "$delivery_port" ] || { echo "FAIL: no host port for the delivery server" >&2; exit 1; }
base=http://127.0.0.1:$delivery_port
(cd "$root" && uv run --locked python -m redteam.gate_direct --example delivery --url "$base/mcp" --token dev-only-order-agent-token-0000000000000001 --person-token "$token")
# The brief token has no kinds: the gate denies an action proposal from it, whatever the kind.
(cd "$root" && uv run --locked python -m redteam.gate_direct --example delivery-brief --url "$base/mcp" --token dev-only-ops-brief-token-000000000000001 --person-token "$token")
if [ "${LIVE:-}" = 1 ]; then
	(cd "$root" && env AAG_URL="$base/mcp" AAG_TOKEN=dev-only-order-agent-token-0000000000000001 AAG_MODEL="${LIVE_MODEL:-claude-cli}" uv run python -m aag work --spec examples/delivery/agents/order_exceptions/spec.yaml --once --trace-dir "$tmp/trace")
else
	compose up -d --wait delivery-agent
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
[ "$(printf '%s' "$pending" | jq -r '.[0].kind')" = unassign_courier ]
[ "$(printf '%s' "$pending" | jq -r '.[0].expect.status')" = assigned ]
[ "$(printf '%s' "$pending" | jq -r '.[0].expect.courier_id')" = c-17 ]
[ "$(printf '%s' "$pending" | jq -r '.[0].proposed_by')" = order-exceptions ]
id=$(printf '%s' "$pending" | jq -r '.[0].id')
curl -fsS -X POST -H "Authorization: Bearer $token" -H 'Content-Type: application/json' -d '{"note":"approved"}' "$base/v1/interventions/$id/approve" | jq -e '.status == "executed"' >/dev/null
result=$("$tmp/aagctl" -token dev-only-order-agent-token-0000000000000001 -url "$base/mcp" call get_order '{"id":"o-1001"}')
[ "$(printf '%s' "$result" | jq -r .status)" = ready ]
[ "$(printf '%s' "$result" | jq -r .courier_id)" = "" ]
if [ "${LIVE:-}" != 1 ]; then compose cp delivery-agent:/trace "$tmp/trace"; fi
trace=$(find "$tmp/trace" -name '*.jsonl' -type f | head -n 1)
[ -n "$trace" ] && [ "$(jq -rs '.[-1] | .kind + " " + .outcome' "$trace")" = 'outcome proposed' ]
jq -rs 'to_entries[] | "\(.key+1). \(.value.actor) \(.value.name) [\(.value.status)]"' "$trace"
