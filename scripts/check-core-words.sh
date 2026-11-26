#!/bin/sh
# Fails if the given directories (default: core/ and agents/) contain, in code, tests or comments, a
# word that belongs to an example domain. The SQL clause ORDER BY is not the example word "order"
# and is ignored.
set -eu
words='orders?|shoppers?|couriers?|tickets?|refunds?|delivery'
[ "$#" -gt 0 ] || set -- core agents
if grep -rniE --exclude-dir=.git --exclude-dir=.venv --exclude-dir=__pycache__ "\\b($words)\\b" "$@" | sed -E 's/ORDER BY//Ig' | grep -iE "\\b($words)\\b"; then
	echo "$* must stay free of example-domain words" >&2
	exit 1
fi
