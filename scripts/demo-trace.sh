#!/bin/sh
# The tracing demo: brings up the support stack with its collector and Jaeger, lets the agent
# propose a refund, approves it over HTTP, and asserts in Jaeger's HTTP API that one proposal
# shows as two traces joined by aag.intervention_id: the agent's run (with the gate's propose
# span under its act step) and the approval (re-check and execute), with no content in any span.
# SHOT=1 also writes docs/img/trace-proposal.png from the Jaeger page (needs Chrome, see
# demo-console.sh). KEEP=1 leaves the stack up and prints the Jaeger URL (Ctrl-C stops it).
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
run_id=$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')
project="aag-trace-$run_id"
export AAG_SUPPORT_PORT=
compose(){ docker compose -p "$project" -f "$root/deploy/compose.yaml" --profile support "$@"; }
tmp=$(mktemp -d)
chrome_pid=""
cleanup(){
	[ -z "$chrome_pid" ] || { kill "$chrome_pid" 2>/dev/null || true; wait "$chrome_pid" 2>/dev/null || true; }
	compose down -v --remove-orphans >/dev/null 2>&1 || true
	rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

fail() {
	echo "FAIL: $*" >&2
	[ ! -s "$tmp/spans.json" ] || jq -c '.[] | {trace, id, parent, name, service}' "$tmp/spans.json" >&2
	exit 1
}
expect() { [ "$2" = "$3" ] || fail "$1: got '$2', want '$3'"; echo "   ok: $1"; }

compose up -d --build --wait
# Docker picks Jaeger's host port unless AAG_JAEGER_PORT is set; read back what it chose.
jaeger_port=$(compose port jaeger 16686 | sed 's/.*://')
[ -n "$jaeger_port" ] || fail "no host port for Jaeger"
jaeger="http://127.0.0.1:$jaeger_port"
# Docker picks the host port unless AAG_SUPPORT_PORT is set; read back what it chose.
support_port=$(compose port support-server 8090 | sed 's/.*://')
[ -n "$support_port" ] || fail "no host port for the support server"
base=http://127.0.0.1:$support_port
token=dev-only-support-person-token-000000000001

pending=''
n=0
while [ "$n" -lt 60 ]; do
	pending=$(curl -fsS -H "Authorization: Bearer $token" "$base/v1/interventions?status=pending_approval")
	[ "$(printf '%s' "$pending" | jq 'length')" -eq 1 ] && break
	n=$((n+1)); sleep 1
done
[ "$(printf '%s' "$pending" | jq 'length')" -eq 1 ] || fail "no single pending intervention after 60 s"
id=$(printf '%s' "$pending" | jq -r '.[0].id')
approved=$(curl -fsS -X POST -H "Authorization: Bearer $token" -H 'Content-Type: application/json' -d '{"note":"approved"}' "$base/v1/interventions/$id/approve")
printf '%s' "$approved" | jq -e '.status == "executed"' >/dev/null
decider=$(printf '%s' "$approved" | jq -r '.decided_by')
echo "approved intervention $id"

# Jaeger 2.22 serves its query API at /api/v3 (OTLP JSON, one object per chunk); the older
# /api/traces is gone. spans.json is one flat list of {trace, id, parent, name, service, tags}.
flatten='[.[].result.resourceSpans[] | (.resource.attributes[] | select(.key == "service.name") | .value.stringValue) as $svc
	| .scopeSpans[].spans[] | {trace: .traceId, id: .spanId, parent: .parentSpanId, name: .name, service: $svc,
	tags: ([.attributes[]? | {key: .key, value: (.value | to_entries[0].value | tostring)}])}]'
n=0
while [ "$n" -lt 60 ]; do
	curl -fsS -G "$jaeger/api/v3/traces" --data-urlencode "query.service_name=support-server" \
		--data-urlencode "query.attributes[aag.intervention_id]=$id" \
		--data-urlencode "query.start_time_min=2000-01-01T00:00:00Z" --data-urlencode "query.start_time_max=2100-01-01T00:00:00Z" \
		>"$tmp/raw.json" 2>/dev/null || true
	jq -s "$flatten" "$tmp/raw.json" >"$tmp/spans.json" 2>/dev/null || echo '[]' >"$tmp/spans.json"
	# The servers and the agent flush on their own timers: wait for both sides.
	jq -e '[.[].name] as $n | ($n | index("gate.execute")) and ($n | index("gate act")) and ($n | index("gate.propose"))' "$tmp/spans.json" >/dev/null 2>&1 && break
	n=$((n+1)); sleep 1
done
echo "asserting on Jaeger's traces"

expect "two traces for the intervention" "$(jq '[.[].trace] | unique | length' "$tmp/spans.json")" 2
names=$(jq -r '[.[].name] | unique | join(" ")' "$tmp/spans.json")
for want in gate.propose gate.approve gate.recheck gate.execute; do
	case " $names " in *" $want "*) echo "   ok: span $want" ;; *) fail "no span $want in: $names" ;; esac
done

# gate.propose has a parent span in the agents' service, and sits in the trace of the agent's JSONL.
parent_service=$(jq -r '. as $all | .[] | select(.name == "gate.propose") | .parent as $p | $all[] | select(.id == $p) | .service' "$tmp/spans.json")
expect "gate.propose parent is in service agents" "$parent_service" agents
propose_trace=$(jq -r '.[] | select(.name == "gate.propose") | .trace' "$tmp/spans.json")
compose cp support-agent:/trace "$tmp/trace"
jsonl=$(find "$tmp/trace" -name '*.jsonl' -type f | head -n 1)
[ -n "$jsonl" ] || fail "no agent trace file"
expect "trace id matches the agent's JSONL record" "$propose_trace" "$(jq -rs '.[0].trace_id' "$jsonl")"
approve_trace=$(jq -r '.[] | select(.name == "gate.approve") | .trace' "$tmp/spans.json")
[ "$approve_trace" != "$propose_trace" ] || fail "the approval is in the agent's trace"

# No content in any span: no input or output, no token, and the decider's id is hashed.
expect "no aag.input or aag.output tag" "$(jq '[.[].tags[] | select(.key == "aag.input" or .key == "aag.output")] | length' "$tmp/spans.json")" 0
expect "no dev token in any tag value" "$(jq '[.[].tags[] | select(.value | test("dev-only-"))] | length' "$tmp/spans.json")" 0
expect "decider id is not in any tag value" "$(jq --arg d "$decider" '[.[].tags[] | select(.value == $d)] | length' "$tmp/spans.json")" 0

if [ -n "${SHOT:-}" ]; then
	"$root/scripts/trace-shot.sh" "$jaeger" "$propose_trace" "$root/docs/img/trace-proposal.png" "$tmp"
fi
if [ -n "${KEEP:-}" ]; then
	echo "Jaeger: $jaeger/search?service=support-server (trace: $jaeger/trace/$propose_trace)"
	echo "Ctrl-C to stop"
	while :; do sleep 1; done
fi
echo "trace demo ok"
