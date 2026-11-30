#!/bin/sh
# Records the silent video of the project: a 1280x720 H.264 mp4 of about three minutes with burned-in
# captions, with no human input. The shot list and the captions are in docs/video-script.md.
# It runs make demo-support, make demo-a2a and two make walk patterns once and keeps their real output for the
# terminal shots (each brings up and removes its own stack), then brings up the
# support stack (with Jaeger), seeds a second proposal and a report as the agent, and records each shot
# in a headless Chrome (scripts/video-record.mjs). ffmpeg assembles the frames at a constant 30 fps.
# OUT is the mp4 (default $TMPDIR/aag-v2.mp4); Chrome is $CHROME (see demo-console.sh).
# Stops the stack and Chrome and removes its temporary files either way. Needs Docker, uv, Go, Node,
# jq, ffmpeg and Chrome.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
out=${OUT:-${TMPDIR:-/tmp}/aag-v2.mp4}
run_id=$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')
project="aag-video-$run_id"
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
	exit 1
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

for tool in ffmpeg ffprobe node jq docker go uv; do
	command -v "$tool" >/dev/null 2>&1 || fail "$tool is required and is not on PATH"
done
chrome=$(find_chrome)

person_token=dev-only-support-person-token-000000000001
agent_token=dev-only-ticket-agent-token-000000000001
refund_reason="damaged item, eligible for a partial refund"
reject_reason="second proposal made for this video through the agent API, to show a reject"

echo "capturing the real output of make demo-support"
make -C "$root" demo-support >"$tmp/demo-support.raw" 2>&1 || { cat "$tmp/demo-support.raw" >&2; fail "make demo-support failed"; }
# Keep the command's own lines; drop the image build log and the container status lines.
grep -vE '^#[0-9]+ |^ ?(Container|Network|Volume|Image) |^ aag-support|^[[:space:]]*$' "$tmp/demo-support.raw" >"$tmp/demo-support.txt" || true
[ -s "$tmp/demo-support.txt" ] || fail "make demo-support printed nothing"

echo "capturing the real output of make demo-a2a (it brings up and removes its own stack)"
make -C "$root" demo-a2a >"$tmp/demo-a2a.raw" 2>&1 || { cat "$tmp/demo-a2a.raw" >&2; fail "make demo-a2a failed"; }
grep -vE '^#[0-9]+ |^ ?(Container|Network|Volume|Image) |^ aag-|^[[:space:]]*$' "$tmp/demo-a2a.raw" >"$tmp/demo-a2a.txt" || true
[ -s "$tmp/demo-a2a.txt" ] || fail "make demo-a2a printed nothing"

# The two walks are keyless and need no stack; the page generator keeps the lines that tell the story.
echo "capturing the real output of make walk (reflection, orchestrator_workers)"
make -C "$root" walk P=reflection >"$tmp/walk-reflection.txt" 2>&1 || { cat "$tmp/walk-reflection.txt" >&2; fail "make walk P=reflection failed"; }
make -C "$root" walk P=orchestrator_workers >"$tmp/walk-brief.txt" 2>&1 || { cat "$tmp/walk-brief.txt" >&2; fail "make walk P=orchestrator_workers failed"; }

echo "generating the static pages"
mkdir -p "$tmp/pages" "$tmp/frames"
node "$root/scripts/video-pages.mjs" "$tmp/pages" "$tmp/demo-support.txt" "$root/redteam/REPORT.md" "$root/EVALS.md" \
	"$tmp/walk-reflection.txt" "$tmp/demo-a2a.txt" "$tmp/walk-brief.txt"

echo "bringing up the support stack"
compose up -d --build --wait
jaeger_port=$(compose port jaeger 16686 | sed 's/.*://')
[ -n "$jaeger_port" ] || fail "no host port for Jaeger"
jaeger="http://127.0.0.1:$jaeger_port"
# Docker picks the host port unless AAG_SUPPORT_PORT is set; read back what it chose.
support_port=$(compose port support-server 8090 | sed 's/.*://')
[ -n "$support_port" ] || fail "no host port for the support server"
base=http://127.0.0.1:$support_port
(cd "$root" && go build -o "$tmp/aagctl" ./cmd/aagctl)
ctl() { "$tmp/aagctl" -token "$agent_token" -url "$base/mcp" call "$1" "$2"; }
api() { curl -fsS -H "Authorization: Bearer $person_token" "$base$1"; }

n=0
pending=''
while [ "$n" -lt 60 ]; do
	pending=$(api '/v1/interventions?status=pending_approval')
	[ "$(printf '%s' "$pending" | jq 'length')" -eq 1 ] && break
	n=$((n+1)); sleep 1
done
[ "$(printf '%s' "$pending" | jq 'length')" -eq 1 ] || fail "no single pending intervention after 60 s"
id=$(printf '%s' "$pending" | jq -r '.[0].id')
[ "$(printf '%s' "$pending" | jq -r '.[0].reason')" = "$refund_reason" ] || fail "the agent's reason changed: update refund_reason"

echo "seeding a report as the agent"
task_id=$(compose exec -T postgres psql -U aag -d aag -Atc 'select id from tasks limit 1' | tr -d '\r\n')
[ -n "$task_id" ] || fail "no task id in the database"
report=$(jq -nc --arg t "$task_id" '{task_id:$t,title:"Ticket t-2001: refund proposed",body:"Damaged item, 18.00 of 42.00 paid. A person decides; nothing has run.",evidence:["get_ticket","get_ticket_order"]}')
ctl submit_report "$report" | jq -e '.id' >/dev/null

echo "starting headless Chrome: $chrome"
"$chrome" --headless=new --remote-debugging-port=0 --user-data-dir="$tmp/chrome" --no-first-run --hide-scrollbars \
	--force-device-scale-factor=1 --no-default-browser-check about:blank >"$tmp/chrome.log" 2>&1 &
chrome_pid=$!
n=0
until [ -s "$tmp/chrome/DevToolsActivePort" ]; do
	kill -0 "$chrome_pid" 2>/dev/null || { cat "$tmp/chrome.log" >&2; fail "Chrome exited early"; }
	n=$((n + 1))
	[ "$n" -lt 300 ] || fail "Chrome did not open a DevTools port in 30 s"
	sleep 0.1
done
devtools_port=$(head -n 1 "$tmp/chrome/DevToolsActivePort")

# The context for the recorder; the trace URLs are filled in once the approval has happened.
write_context() { # propose-trace-url approve-trace-url
	jq -n --arg base "$base" --arg pt "$person_token" --arg at "$agent_token" --arg rr "$refund_reason" --arg jr "$reject_reason" \
		--arg dir "$tmp/pages" --arg p "$1" --arg a "$2" \
		'{base:$base, personToken:$pt, agentToken:$at, refundReason:$rr, rejectReason:$jr, proposeTraceUrl:$p, approveTraceUrl:$a,
		pages:{title:("file://"+$dir+"/title.html"), terminal:("file://"+$dir+"/terminal.html"), pattern:("file://"+$dir+"/pattern.html"), a2a:("file://"+$dir+"/a2a.html"), brief:("file://"+$dir+"/brief.html"), verdicts:("file://"+$dir+"/verdicts.html"), report:("file://"+$dir+"/report.html"), closing:("file://"+$dir+"/closing.html")}}' >"$tmp/context.json"
}
record() { node "$root/scripts/video-record.mjs" "$devtools_port" "$1" "$tmp/context.json" "$tmp/frames" || fail "recording $1 failed"; }

write_context "" ""
record readonly
record console

[ "$(api '/v1/interventions' | jq -r --arg i "$id" '.[] | select(.id == $i) | .status')" = executed ] || fail "the refund did not execute"
echo "finding the two traces in Jaeger"
flatten='[.[].result.resourceSpans[] | (.resource.attributes[] | select(.key == "service.name") | .value.stringValue) as $svc
	| .scopeSpans[].spans[] | {trace: .traceId, id: .spanId, parent: .parentSpanId, name: .name, service: $svc}]'
n=0
while [ "$n" -lt 90 ]; do
	curl -fsS -G "$jaeger/api/v3/traces" --data-urlencode "query.service_name=support-server" \
		--data-urlencode "query.attributes[aag.intervention_id]=$id" \
		--data-urlencode "query.start_time_min=2000-01-01T00:00:00Z" --data-urlencode "query.start_time_max=2100-01-01T00:00:00Z" \
		>"$tmp/raw.json" 2>/dev/null || true
	jq -s "$flatten" "$tmp/raw.json" >"$tmp/spans.json" 2>/dev/null || echo '[]' >"$tmp/spans.json"
	jq -e '[.[].name] as $n | ($n | index("gate.execute")) and ($n | index("gate act")) and ($n | index("gate.propose")) and ($n | index("gate.recheck"))' "$tmp/spans.json" >/dev/null 2>&1 && break
	n=$((n+1)); sleep 1
done
propose_trace=$(jq -r '.[] | select(.name == "gate.propose") | .trace' "$tmp/spans.json" | head -n 1)
approve_trace=$(jq -r '.[] | select(.name == "gate.approve") | .trace' "$tmp/spans.json" | head -n 1)
[ -n "$propose_trace" ] && [ -n "$approve_trace" ] && [ "$propose_trace" != "$approve_trace" ] || fail "the two traces are not in Jaeger"
write_context "$jaeger/trace/$propose_trace" "$jaeger/trace/$approve_trace"

# One pending proposal per ticket: restart the server, which resets the ticket to open (the ledger and
# the report stay in Postgres), stop the scripted agent so it cannot propose again, and propose as it.
echo "restarting the server for a second proposal"
compose stop support-agent >/dev/null 2>&1
compose restart support-server >/dev/null 2>&1
# A restart can give the server a new free host port; read it back and update the recorder's context.
support_port=$(compose port support-server 8090 | sed 's/.*://')
[ -n "$support_port" ] || fail "no host port for the support server after the restart"
base=http://127.0.0.1:$support_port
jq --arg base "$base" '.base = $base' "$tmp/context.json" >"$tmp/context.new" && mv "$tmp/context.new" "$tmp/context.json"
n=0
until curl -fsS "$base/healthz" >/dev/null 2>&1; do
	n=$((n+1)); [ "$n" -lt 60 ] || fail "the server did not come back in 60 s"
	sleep 1
done
second=$(jq -nc --arg r "$reject_reason" --arg k "video-$run_id" \
	'{kind:"refund",subject:{kind:"ticket",id:"t-2001"},reason:$r,evidence:["the ticket is open","policy:RP-03"],args:{amount_cents:1800,reason_code:"damaged_item"},expect:{status:"open",paid_cents:"4200",refunded_cents:"0"},client_key:$k}')
[ "$(ctl propose "$second" | jq -r .status)" = pending_approval ] || fail "the second proposal is not pending"
record console2
record jaeger
record title
record terminal
record pattern
record a2a
record brief
record verdicts
record report
record closing

echo "encoding $out"
{
	echo 'ffconcat version 1.0'
	for n in title terminal console console2 readonly jaeger pattern a2a brief verdicts report closing; do cat "$tmp/frames/$n/concat.txt"; done
} >"$tmp/all.txt"
# The concat demuxer drops the last duration unless the last file is named again, and a bare repeat
# is held for that file's full duration once more: repeat it for one frame first, then name it bare.
last=$(grep '^file ' "$tmp/all.txt" | tail -n 1)
printf '%s\nduration 0.0333\n%s\n' "$last" "$last" >>"$tmp/all.txt"
mkdir -p "$(dirname "$out")"
ffmpeg -y -loglevel error -f concat -safe 0 -i "$tmp/all.txt" -vf "fps=30,scale=1280:720,format=yuv420p" \
	-c:v libx264 -pix_fmt yuv420p -crf 28 -movflags +faststart "$out"
echo "wrote $out"
