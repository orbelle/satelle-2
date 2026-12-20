#!/bin/sh
set -eu

if [ $# -ne 1 ]; then
	echo "usage: scripts/perf.sh BASE" >&2
	exit 2
fi
cd "$(dirname "$0")/.."
exec go run ./cmd/perf -rounds "${PERF_ROUNDS:-3}" "$1"
