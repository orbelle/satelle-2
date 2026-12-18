#!/bin/sh
set -eu
if ! command -v riskelle >/dev/null 2>&1; then
	echo "riskelle-score.sh: riskelle (orbelle) is not on PATH on this host; install it, or remove the riskelle check through a process item" >&2
	exit 127
fi
base="${SATELLE_BASE:?riskelle-score.sh: SATELLE_BASE names the base the presented revision is scored against}"
revision=$(git rev-parse --verify HEAD)
exec riskelle score --format markdown --base "$base" --head "$revision"
