#!/bin/sh
# Writes a PNG of a trace's Jaeger page. Usage: trace-shot.sh <jaeger-url> <trace-id> <out.png> <tmp-dir>
# Launches its own headless Chrome ($CHROME, else the macOS app, else google-chrome or chromium).
set -eu
jaeger=$1 trace_id=$2 out=$3 tmp=$4
root=$(cd "$(dirname "$0")/.." && pwd)
find_chrome() {
	if [ -n "${CHROME:-}" ]; then echo "$CHROME"; return; fi
	mac="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	if [ -x "$mac" ]; then echo "$mac"; return; fi
	for c in google-chrome chromium; do
		if command -v "$c" >/dev/null 2>&1; then command -v "$c"; return; fi
	done
	echo "no Chrome found: set CHROME" >&2; exit 1
}
chrome=$(find_chrome)
"$chrome" --headless=new --remote-debugging-port=0 --user-data-dir="$tmp/shot-chrome" --no-first-run \
	--no-default-browser-check about:blank >"$tmp/shot-chrome.log" 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true' EXIT
n=0
until [ -s "$tmp/shot-chrome/DevToolsActivePort" ]; do
	kill -0 "$pid" 2>/dev/null || { cat "$tmp/shot-chrome.log" >&2; echo "Chrome exited early" >&2; exit 1; }
	n=$((n + 1))
	[ "$n" -lt 300 ] || { echo "Chrome did not open a DevTools port in 30 s" >&2; exit 1; }
	sleep 0.1
done
mkdir -p "$(dirname "$out")"
node "$root/scripts/trace-shot.mjs" "$jaeger/trace/$trace_id" "$(head -n 1 "$tmp/shot-chrome/DevToolsActivePort")" "$out"
