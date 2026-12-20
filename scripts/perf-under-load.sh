#!/bin/sh
set -eu

if [ $# -lt 1 ] || [ $# -gt 2 ]; then
	echo "usage: scripts/perf-under-load.sh BASE [RUNS]" >&2
	exit 2
fi
base=$1
runs=${2:-3}
limit=${PERF_UNDER_LOAD_SECONDS:-600}
cores=$(getconf _NPROCESSORS_ONLN)
load=$((cores / 2))
[ "$load" -ge 1 ] || load=1
here=$(dirname "$0")
perf=${PERF_COMMAND:-$here/perf.sh}
start=$(date +%s)
deadline=$((start + limit))

spinners=""
stop() {
	for pid in $spinners; do
		kill "$pid" 2>/dev/null || true
	done
	wait 2>/dev/null || true
}
trap stop EXIT
trap 'exit 130' INT TERM

i=0
while [ "$limit" -gt 0 ] && [ "$i" -lt "$load" ]; do
	timeout "$limit" sh -c 'while :; do :; done' &
	spinners="$spinners $!"
	i=$((i + 1))
done

echo "perf-under-load: running $perf $base $runs times beside $load CPU-bound processes on $cores cores, within ${limit}s"
failed=0
run=1
while [ "$run" -le "$runs" ]; do
	left=$((deadline - $(date +%s)))
	if [ "$left" -le 0 ]; then
		echo "perf-under-load: ${limit}s passed before run $run of $runs"
		failed=$((failed + runs - run + 1))
		break
	fi
	if timeout -k 10 "$left" sh "$perf" "$base"; then
		echo "perf-under-load: run $run of $runs passed"
	else
		echo "perf-under-load: run $run of $runs failed or passed ${limit}s"
		failed=$((failed + 1))
	fi
	run=$((run + 1))
done
echo "perf-under-load: $failed of $runs runs failed in $(($(date +%s) - start))s"
[ "$failed" -eq 0 ]
