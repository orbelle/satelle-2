#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start live "$@"
shift
ABSENT=" $* "
for app; do
	printf 'satelle-2-%s\n' $KINDS | grep -Fqx -e "$app" || refuse "reading the arguments" "'$app' is not a service; usage: scripts/release/live.sh COMMIT [SERVICE-NOT-DEPLOYED-YET...]"
done
need gh curl
LIMIT=${RELEASE_LIVE_SECONDS:-7200}
POLL=${RELEASE_POLL_SECONDS:-15}

field() { grep -o "\"$1\": *\"[^\"]*\"" "$SCRATCH/healthz" | head -n 1 | cut -d '"' -f 4; }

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
behind=''
absent=''
for kind in $KINDS; do
	app=satelle-2-$kind
	if curl -q -fsS --max-time 10 --retry 3 "https://$app.fly.dev/healthz" >"$SCRATCH/healthz" 2>"$SCRATCH/err"; then
		runs=$(field commit)
		say "$app answers with version $(field version) at commit ${runs:-unnamed}"
		[ "$runs" = "$COMMIT" ] || behind="$behind, $app runs ${runs:-an unnamed commit}"
		continue
	fi
	case $ABSENT in
	*" $app "*)
		say "$app is not deployed yet"
		absent="$absent $app"
		;;
	*) behind="$behind, $app does not answer ($(reason "$SCRATCH/err"))" ;;
	esac
done
[ -z "$behind" ] || fail "checking that every service runs $COMMIT" "${behind#, }: $url"
if [ -n "$absent" ]; then
	say "$COMMIT is delivered to the deployed services; not deployed yet:$absent: $url"
else
	say "$COMMIT is live: $url"
fi
