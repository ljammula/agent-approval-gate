#!/bin/sh
# Fails if any package under core/ depends on a package under examples/, or on the OpenTelemetry
# SDK or an exporter (core/ uses the API only; the telemetry package installs the SDK).
set -eu
deps=$(go list -deps -test -f '{{.ImportPath}}' ./core/... | grep '/examples/' || true)
if [ -n "$deps" ]; then
	echo "core/ must not depend on examples/:" >&2
	echo "$deps" >&2
	exit 1
fi
# Tests may use the SDK's in-memory exporter, so only non-test dependencies are checked.
sdk=$(go list -deps -f '{{.ImportPath}}' ./core/... | grep -E 'go\.opentelemetry\.io/otel/(sdk|exporters)' || true)
if [ -n "$sdk" ]; then
	echo "core/ must not depend on the OpenTelemetry SDK or an exporter:" >&2
	echo "$sdk" >&2
	exit 1
fi
# Test-support packages (core/.../gatetest, dbtest, ...) may be imported by tests only. A package
# that is itself test support may import another one.
bad=$(go list -f '{{.ImportPath}} {{join .Imports " "}}' ./core/... | awk '
	$1 !~ /test$/ { for (i = 2; i <= NF; i++) if ($i ~ /\/core\/.*test$/) print $1 " imports " $i }')
if [ -n "$bad" ]; then
	echo "non-test code under core/ must not import a test-support package:" >&2
	echo "$bad" >&2
	exit 1
fi
