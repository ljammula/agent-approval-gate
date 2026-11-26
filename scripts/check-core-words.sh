#!/bin/sh
# Fails if core/ (code, tests, comments) contains a word that belongs to an example domain.
# The SQL clause ORDER BY is not the example word "order" and is ignored.
set -eu
words='orders?|shoppers?|couriers?|tickets?|refunds?|delivery'
if grep -rniE --exclude-dir=.git "\\b($words)\\b" core/ | sed -E 's/ORDER BY//Ig' | grep -iE "\\b($words)\\b"; then
	echo "core/ must stay free of example-domain words" >&2
	exit 1
fi
