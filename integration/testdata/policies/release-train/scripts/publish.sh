#!/bin/sh
set -eu
if [ "$#" -lt 2 ] || [ -z "$1" ] || [ -z "$2" ]; then
	echo "usage: publish.sh SHA MAIN [WORKFLOW]" >&2
	exit 2
fi
sha=$1
main=$2
workflow=${3:-release.yml}
title="Release $sha"
find_for=${SATELLE_PUBLISH_FIND_SECONDS:-120}
if ! command -v gh >/dev/null 2>&1; then
	echo "publish: gh is not installed here, so $sha is not published; the landing stands" >&2
	exit 1
fi
runs() {
	gh run list --workflow "$workflow" --event workflow_dispatch --limit 50 \
		--json databaseId,displayTitle --jq ".[] | select(.displayTitle == \"$title\") | .databaseId"
}
before=" $(runs | tr '\n' ' ') "
gh workflow run "$workflow" --ref "$main" -f commit="$sha"
run=
waited=0
while :; do
	for id in $(runs); do
		case "$before" in
			*" $id "*) ;;
			*) run=$id; break ;;
		esac
	done
	[ -n "$run" ] && break
	if [ "$waited" -ge "$find_for" ]; then
		echo "publish: dispatched $workflow on $main for $sha, but no run titled \"$title\" appeared within ${find_for}s" >&2
		exit 1
	fi
	sleep 5
	waited=$((waited + 5))
done
echo "publish: $workflow run $run publishes $sha"
if ! gh run watch "$run" --exit-status --interval 10; then
	echo "publish: $workflow run $run failed, so $sha is not published; the landing stands" >&2
	exit 1
fi
echo "publish: $workflow run $run published $sha"
