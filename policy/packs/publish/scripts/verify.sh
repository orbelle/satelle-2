#!/bin/sh
set -eu
if [ "$#" -lt 2 ] || [ -z "$1" ] || [ -z "$2" ]; then
	echo "usage: verify.sh FLY_APP URL [COMMAND_SET]" >&2
	exit 2
fi
app=$1
url=${2%/}
commit=$(git rev-parse HEAD)
want_commands=${3:-}
if [ -z "$want_commands" ] && [ -f go.mod ] && [ -d cmd/dist ]; then
	want_commands=$(go run ./cmd/dist -commands)
fi
fly=${FLYCTL:-flyctl}
if ! command -v "$fly" >/dev/null 2>&1; then
	echo "verify: $fly is not installed here, so the machines of $app cannot be listed" >&2
	exit 1
fi
if ! command -v jq >/dev/null 2>&1; then
	echo "verify: jq is not installed here, so the machines of $app cannot be read" >&2
	exit 1
fi
machines=$("$fly" machines list --app "$app" --json | jq -r '.[].id')
if [ -z "$machines" ]; then
	echo "verify: $app has no machine" >&2
	exit 1
fi
failed=0
for machine in $machines; do
	headers=$(curl -fsS --max-time 10 -o /dev/null -D - -H "fly-force-instance-id: $machine" "$url/healthz" | tr -d '\r') || headers=
	got_commit=$(printf '%s\n' "$headers" | sed -n 's/^[Ss]atelle-[Cc]ommit: *//p')
	got_commands=$(printf '%s\n' "$headers" | sed -n 's/^[Ss]atelle-[Cc]ommands: *//p')
	if [ "$got_commit" != "$commit" ]; then
		echo "verify: machine $machine of $app names commit ${got_commit:-none} on /healthz, not $commit"
		failed=1
		continue
	fi
	if [ -n "$want_commands" ] && [ "$got_commands" != "$want_commands" ]; then
		echo "verify: machine $machine of $app names command set ${got_commands:-none} on /healthz, not $want_commands"
		failed=1
		continue
	fi
	echo "verify: machine $machine of $app names $commit and command set ${got_commands:-none}"
done
exit "$failed"
