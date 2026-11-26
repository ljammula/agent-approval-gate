#!/bin/sh
# Fails if core/ (code, tests, comments) contains a word that belongs to an example domain.
set -eu
words='orders?|shoppers?|couriers?|tickets?|refunds?|delivery'
if grep -rniE "\\b($words)\\b" core/; then
	echo "core/ must stay free of example-domain words" >&2
	exit 1
fi
