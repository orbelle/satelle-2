#!/bin/sh
set -eu

runs=${1:-50}
limit=${LATENCY_UNDER_LOAD_SECONDS:-1800}
cores=$(getconf _NPROCESSORS_ONLN)

spinners=""
stop() {
	for pid in $spinners; do
		kill "$pid" 2>/dev/null || true
	done
	wait 2>/dev/null || true
}
trap stop EXIT INT TERM

i=0
while [ "$i" -lt "$cores" ]; do
	timeout "$limit" sh -c 'while :; do :; done' &
	spinners="$spinners $!"
	i=$((i + 1))
done

echo "running the streaming latency test $runs times beside $cores CPU-bound processes"
go test -count="$runs" -timeout "${limit}s" -run '^TestAC2ACommandAnswersAsFastWhileAnotherHostStreamsObservations$' ./replica
