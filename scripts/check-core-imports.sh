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
