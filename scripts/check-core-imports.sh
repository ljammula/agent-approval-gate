#!/bin/sh
# Fails if any package under core/ depends on a package under examples/.
set -eu
deps=$(go list -deps -test -f '{{.ImportPath}}' ./core/... | grep '/examples/' || true)
if [ -n "$deps" ]; then
	echo "core/ must not depend on examples/:" >&2
	echo "$deps" >&2
	exit 1
fi
