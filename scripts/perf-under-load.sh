#!/bin/sh
set -eu

if [ $# -lt 1 ] || [ $# -gt 2 ]; then
	echo "usage: scripts/perf-under-load.sh BASE [RUNS]" >&2
	exit 2
fi
base=$1
runs=${2:-10}
limit=${PERF_UNDER_LOAD_SECONDS:-7200}
cores=$(getconf _NPROCESSORS_ONLN)
here=$(dirname "$0")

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

echo "running scripts/perf.sh $base $runs times beside $cores CPU-bound processes"
failed=0
run=1
while [ "$run" -le "$runs" ]; do
	if sh "$here/perf.sh" "$base"; then
		echo "perf-under-load: run $run of $runs passed"
	else
		echo "perf-under-load: run $run of $runs failed"
		failed=$((failed + 1))
	fi
	run=$((run + 1))
done
echo "perf-under-load: $failed of $runs runs failed"
[ "$failed" -eq 0 ]
