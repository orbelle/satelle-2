#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start live "$@"
need gh curl
LIMIT=${RELEASE_LIVE_SECONDS:-7200}
POLL=${RELEASE_POLL_SECONDS:-15}

waited=0
id=''
state=''
while :; do
	try "reading the run of deploy.yml" gh run list --commit "$COMMIT" --event push --limit 20 --json databaseId,status,conclusion,url,workflowName \
		--jq '[.[] | select(.workflowName == "deploy")][0] // empty | "\(.databaseId) \(.status) \(.url) \(.conclusion)"'
	read -r id state url conclusion <"$SCRATCH/out" || true
	[ "$state" != completed ] || break
	[ "$waited" -lt "$LIMIT" ] || {
		[ -n "$id" ] || fail "waiting for the run of deploy.yml" "none began for $COMMIT in $waited seconds"
		fail "waiting for the run of deploy.yml" "it is $state after $waited seconds: $url"
	}
	waited=$((waited + POLL))
	sleep "$POLL"
done
if [ "$conclusion" != success ]; then
	try "reading the run $url" gh run view "$id" --json jobs \
		--jq '[.jobs[] | select(.conclusion != "success" and .conclusion != "skipped") | .name + ", " + ([.steps[] | select(.conclusion != "success" and .conclusion != "skipped") | .name][0] // "before its first step")][0] // "no job"'
	fail "$(cat "$SCRATCH/out")" "the run ended as $conclusion: $url"
fi
for kind in $KINDS; do
	app=satelle-2-$kind
	if curl -q -fsS --max-time 10 --retry 3 "https://$app.fly.dev/healthz" >"$SCRATCH/healthz" 2>"$SCRATCH/err"; then
		say "$app answers with version $(grep -o '"version": *"[^"]*"' "$SCRATCH/healthz" | head -n 1 | cut -d '"' -f 4)"
	else
		say "$app does not answer: $(reason "$SCRATCH/err")"
	fi
done
say "$COMMIT is delivered: $url"
