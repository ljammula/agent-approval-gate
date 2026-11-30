#!/bin/sh
# The console presentation run: the support stack with three refund proposals waiting, two of them on
# the SAME partner order, so a viewer sees the second one REFUSED because the order changed after it
# was proposed (the first approval refunded part of the order; the gate re-checks refunded_cents).
#
#   1. the support stack starts with the scripted agent off
#   2. partner shop 1 files two refund requests on order o-5101 over A2A
#   3. the ticket agent proposes a refund for each, and for the seeded ticket t-2001, over MCP
#      (aagctl, deterministic: each proposal expects refunded_cents 0)
#   4. default: prints the console URL, the tokens and a click script, then waits for Ctrl-C
#      CHECK=1: does the presenter's clicks over the HTTP API and asserts the verdicts (CI)
#      SHOT=path.png: does the clicks in a headless Chrome and writes a 1280-wide screenshot
# The stack is removed on exit. Exits non-zero on any mismatch.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
run_id=$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')
project="aag-show-$run_id"
port=$(cd "$root" && uv run --locked python -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
export AAG_SUPPORT_PORT=$port AAG_A2A_URL="http://127.0.0.1:$port/a2a"
base=http://127.0.0.1:$port
compose(){ docker compose -p "$project" -f "$root/deploy/compose.yaml" --profile support "$@"; }
tmp=$(mktemp -d)
chrome_pid=""
cleanup(){
	if [ -n "$chrome_pid" ]; then kill "$chrome_pid" 2>/dev/null || true; wait "$chrome_pid" 2>/dev/null || true; fi
	compose down -v --remove-orphans >/dev/null 2>&1 || true
	rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

partner=dev-only-partner-shop-1-token-0000000001
agent=dev-only-ticket-agent-token-000000000001
person=dev-only-support-person-token-000000000001
order=o-5101
# Two partner refunds on one order of 4200 cents: each is under the auto-refund limit and the sum fits the order.
first_cents=2000
second_cents=1500

fail() { echo "FAIL: $*" >&2; exit 1; }
expect() { [ "$2" = "$3" ] || fail "$1: got '$2', want '$3'"; echo "   ok: $1 = $3"; }

[ -z "${CHECK:-}" ] || [ -z "${SHOT:-}" ] || fail "CHECK and SHOT are separate modes"

rpc() { # method params-json: partner shop 1 over A2A
	body=$(jq -nc --arg m "$1" --argjson p "$2" '{jsonrpc:"2.0",id:1,method:$m,params:$p}')
	curl -fsS -X POST -H "Authorization: Bearer $partner" -H 'A2A-Version: 1.0' -H 'Content-Type: application/json' -d "$body" "$base/a2a"
}
file_request() { # message-id amount
	rpc SendMessage "$(jq -nc --arg id "$1" --arg order "$order" --argjson cents "$2" \
		'{message:{messageId:$id,role:"ROLE_USER",parts:[{text:"My item arrived damaged."},{data:{order_id:$order,claim_code:"damaged_item",amount_cents:$cents}}]}}')" >/dev/null
}
ctl() { "$tmp/aagctl" -token "$agent" -url "$base/mcp" call "$@"; }
api() { # method path [body]
	if [ -n "${3-}" ]; then
		curl -fsS -X "$1" -H "Authorization: Bearer $person" -H 'Content-Type: application/json' -d "$3" "$base$2"
	else
		curl -fsS -X "$1" -H "Authorization: Bearer $person" "$base$2"
	fi
}

# propose_next claims the agent's next task and proposes a refund the ticket supports, as the scripted
# agent does: the expectation is the ticket and order as read now. It prints the ticket id, or
# nothing when there was no task.
propose_next() {
	claim=$(ctl claim_task '{}')
	task_id=$(printf '%s' "$claim" | jq -r '.task.id // empty')
	[ -n "$task_id" ] || return 0
	id=$(printf '%s' "$claim" | jq -r '.task.subject.id')
	t=$(ctl get_ticket "$(jq -nc --arg id "$id" '{id:$id}')")
	body=$(printf '%s' "$t" | jq -c --arg k "console-show-$run_id-$id" '{
		kind: "refund", subject: {kind: "ticket", id: .id},
		reason: "damaged item, eligible for a refund of the amount asked",
		evidence: ["get_ticket showed an open damaged_item ticket", "order was delivered recently", "no prior refunds", "policy:RP-03"],
		expect: {status: .status, paid_cents: (.paid_cents | tostring), refunded_cents: (.refunded_cents | tostring)},
		args: {amount_cents: .requested_cents, reason_code: .claim_code}, client_key: $k}')
	[ "$(ctl propose "$body" | jq -r .status)" = pending_approval ] || fail "the proposal on $id is not pending approval"
	ctl finish_task "$(jq -nc --arg t "$task_id" '{task_id:$t,outcome:"proposed"}')" >/dev/null
	echo "$id"
}

echo "building aagctl"
(cd "$root" && go build -o "$tmp/aagctl" ./cmd/aagctl)

echo "starting the support stack on $base"
compose up -d --build --wait --scale support-agent=0

echo "partner shop 1 files two refund requests on order $order"
file_request show-1 "$first_cents"
file_request show-2 "$second_cents"

echo "the ticket agent proposes a refund for each, and for t-2001"
proposed=""
n=0
while [ "$(echo "$proposed" | wc -w | tr -d ' ')" -lt 3 ]; do
	got=$(propose_next)
	if [ -n "$got" ]; then proposed="$proposed $got"; continue; fi
	n=$((n+1))
	[ "$n" -lt 30 ] || fail "only these tickets were proposed after 30 s:$proposed"
	sleep 1
done
pending=$(api GET '/v1/interventions?status=pending_approval')
expect "pending proposals" "$(printf '%s' "$pending" | jq length)" 3
# Each filed ticket is told apart by the amount it asked for; t-2001 is the seeded one.
ticket_with() { printf '%s' "$pending" | jq -r --argjson c "$1" '[.[] | select(.subject.id != "t-2001" and .args.amount_cents == $c)][0].subject.id'; }
first=$(ticket_with "$first_cents")
second=$(ticket_with "$second_cents")
[ "$first" != null ] && [ "$second" != null ] || fail "no proposal for the filed tickets: $pending"
for id in "$first" "$second" t-2001; do
	expect "$id expects refunded_cents" "$(printf '%s' "$pending" | jq -r --arg id "$id" '[.[] | select(.subject.id == $id)][0].expect.refunded_cents')" 0
done
iv_id() { printf '%s' "$pending" | jq -r --arg id "$1" '[.[] | select(.subject.id == $id)][0].id'; }

if [ -n "${CHECK:-}" ]; then
	echo "the presenter's clicks, over the API"
	done_first=$(api POST "/v1/interventions/$(iv_id "$first")/approve" '{"note":"check"}')
	expect "first approval" "$(printf '%s' "$done_first" | jq -r .status)" executed
	done_second=$(api POST "/v1/interventions/$(iv_id "$second")/approve" '{"note":"check"}')
	expect "second approval" "$(printf '%s' "$done_second" | jq -r .status)" refused
	expect "refusal outcome" "$(printf '%s' "$done_second" | jq -r .outcome)" "refunded_cents: expected \"0\", found \"$first_cents\""
	still=$(ctl get_ticket "$(jq -nc --arg id "$second" '{id:$id}')")
	expect "refused ticket is still open" "$(printf '%s' "$still" | jq -r .status)" open
	expect "order refunded in total" "$(printf '%s' "$still" | jq -r .refunded_cents)" "$first_cents"
	expect "t-2001 still pending" "$(api GET '/v1/interventions?status=pending_approval' | jq -r '[.[].subject.id] | join(",")')" t-2001
	echo "console show ok"
	exit 0
fi

find_chrome() {
	if [ -n "${CHROME:-}" ]; then echo "$CHROME"; return; fi
	mac="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	if [ -x "$mac" ]; then echo "$mac"; return; fi
	for c in google-chrome chromium; do
		if command -v "$c" >/dev/null 2>&1; then command -v "$c"; return; fi
	done
	fail "no Chrome found: set CHROME to a Chrome or Chromium binary"
}

if [ -n "${SHOT:-}" ]; then
	"$(find_chrome)" --headless=new --remote-debugging-port=0 --user-data-dir="$tmp/chrome" --no-first-run \
		--no-default-browser-check about:blank >"$tmp/chrome.log" 2>&1 &
	chrome_pid=$!
	n=0
	until [ -s "$tmp/chrome/DevToolsActivePort" ]; do
		kill -0 "$chrome_pid" 2>/dev/null || { cat "$tmp/chrome.log" >&2; fail "Chrome exited early"; }
		n=$((n + 1))
		[ "$n" -lt 300 ] || fail "Chrome did not open a DevTools port in 30 s"
		sleep 0.1
	done
	mkdir -p "$(dirname "$SHOT")"
	node "$root/scripts/console-shot.mjs" "$base" "$(head -n 1 "$tmp/chrome/DevToolsActivePort")" "$person" "$first" "$second" "$SHOT"
	exit 0
fi

cat <<TEXT

The console:   $base/console/
Person token:  $person
Agent token:   $agent   (read-only: shows the same cards without buttons)

Click script (the page lists three proposals; the two partner refunds are on order $order, paid 4200):
  1. Sign in with the person token.
  2. Approve the refund on ticket $first ($first_cents cents)       -> executed
  3. Approve the refund on ticket $second ($second_cents cents)     -> REFUSED: refunded_cents: expected "0", found "$first_cents"
     (it was proposed when nothing was refunded; the first approval changed the order)
  4. Reject the refund on ticket t-2001 with a note.
  5. Open History: executed shows the first refund, refused shows the second.

Ctrl-C stops the stack.
TEXT
while :; do sleep 1; done
