#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start verify "$@"

need_tool curl "checking the tools" "$BOTH"
need_tool jq "checking the tools" "$BOTH"
need_tool gh "checking the tools" "$BOTH"
require_record
ATTEMPTS=${RELEASE_VERIFY_ATTEMPTS:-30}
INTERVAL=${RELEASE_VERIFY_INTERVAL:-10}
scratch

services=$(record_value '.services[] | .app + " " + .url') || refuse "reading the release record" "$BOTH" "$DIR/$RECORD names no service"
printf '%s\n' "$services" >"$SCRATCH/services"
while read -r app url; do
	n=0
	got=
	while :; do
		n=$((n + 1))
		code=$(curl -sS --max-time 10 -o "$SCRATCH/healthz" -w '%{http_code}' "$url/healthz" 2>"$SCRATCH/curl.log") || code=000
		if [ "$code" = 200 ]; then
			got=$(jq -r '.commit // "none"' "$SCRATCH/healthz" 2>/dev/null) || got=unreadable
			[ "$got" = "$COMMIT" ] && break
			why="$url/healthz answers 200 naming commit $got, not $COMMIT"
		elif [ "$code" = 000 ]; then
			why="$url/healthz is unreachable: $(last_line "$SCRATCH/curl.log")"
		else
			why="$url/healthz answers $code, not 200"
		fi
		[ "$n" -lt "$ATTEMPTS" ] || fail "checking the service" "$app" "$why, after $ATTEMPTS attempts"
		sleep "$INTERVAL"
	done
	say "$app answers $url/healthz 200 naming $COMMIT"
done <"$SCRATCH/services"

record_value '.cli[]' >"$SCRATCH/cli" || refuse "reading the release record" "$BOTH" "$DIR/$RECORD names no CLI asset"
n=0
while :; do
	n=$((n + 1))
	missing=
	if gh release view "$TAG" --json assets --jq '.assets[].name' >"$SCRATCH/assets" 2>"$SCRATCH/gh.log"; then
		while read -r name; do
			grep -qxF "$name" "$SCRATCH/assets" || missing="${missing:+$missing, }$name"
		done <"$SCRATCH/cli"
		[ -z "$missing" ] && break
		why="the GitHub release $TAG of $GH_REPO lacks $missing"
	else
		why="the GitHub release $TAG of $GH_REPO is missing: $(last_line "$SCRATCH/gh.log")"
	fi
	[ "$n" -lt "$ATTEMPTS" ] || fail "checking the CLI release" "$TAG" "$why, after $ATTEMPTS attempts"
	sleep "$INTERVAL"
done
say "the GitHub release $TAG carries $(wc -l <"$SCRATCH/cli" | tr -d ' ') CLI assets"
printf 'commit=%s\ntag=%s\n' "$COMMIT" "$TAG" >"$DIR/verified"
say "verified $COMMIT: each service and the CLI release $TAG"
