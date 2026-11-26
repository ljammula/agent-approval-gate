#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM

cd "$root"
uv build --wheel -o "$tmp/dist"
uv venv "$tmp/venv"
uv pip install --python "$tmp/venv" "$tmp"/dist/*.whl
cp -R examples/minimal "$tmp/minimal"
cd "$tmp/minimal"
"$tmp/venv/bin/aag" eval agents/widget_reset
"$tmp/venv/bin/python" standalone.py
"$tmp/venv/bin/python" -c 'import aag.api'
