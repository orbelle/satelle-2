#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start verify "$@"

need_tool curl "checking the tools" "$BOTH"
need_tool jq "checking the tools" "$BOTH"
ATTEMPTS=${RELEASE_VERIFY_ATTEMPTS:-30}
INTERVAL=${RELEASE_VERIFY_INTERVAL:-10}
WANT_COMMANDS=
if [ -f "$DIR/built" ]; then
	WANT_COMMANDS=$(built_value commands)
fi

skipped() {
	[ -f "$DIR/deployed" ] && grep -qx "skipped=$1" "$DIR/deployed"
}

CHECKED=
for pair in "$SERVER_APP $SERVER_URL" "$SITE_APP $SITE_URL"; do
	app=${pair% *}
	url=${pair#* }
	if skipped "$app"; then
		say "skipped $app: it was not deployed, as it is not provisioned in Fly"
		continue
	fi
	commit=none
	n=0
	while [ "$n" -lt "$ATTEMPTS" ]; do
		n=$((n + 1))
		commit=$(curl -fsS --max-time 10 "$url/healthz" 2>/dev/null | jq -r '.commit // "none"' 2>/dev/null) || commit=unreachable
		[ -n "$commit" ] || commit=unreachable
		[ "$commit" = "$COMMIT" ] && break
		[ "$n" -ge "$ATTEMPTS" ] || sleep "$INTERVAL"
	done
	[ "$commit" = "$COMMIT" ] ||
		fail "checking /healthz" "$app" "$url/healthz names commit $commit, not $COMMIT, after $ATTEMPTS attempts"
	say "$app ($url/healthz) names commit $COMMIT"
	CHECKED="${CHECKED:+$CHECKED and }$app"
done

if [ -n "$WANT_COMMANDS" ] && ! skipped "$SERVER_APP"; then
	commands=$(curl -fsS --max-time 10 "$SERVER_URL/v1/hub" 2>/dev/null | jq -r '.commands // 0' 2>/dev/null) || commands=unreachable
	[ "$commands" = "$WANT_COMMANDS" ] ||
		fail "checking the hub command set" "$SERVER_APP" "$SERVER_URL/v1/hub reports command set $commands, but the build at $COMMIT has $WANT_COMMANDS"
fi
(mkdir -p "$DIR" && printf 'commit=%s\n' "$COMMIT" >"$DIR/verified.tmp" && mv "$DIR/verified.tmp" "$DIR/verified") 2>/dev/null ||
	fail "recording the verification" "$BOTH" "cannot write $DIR/verified"
say "verified $COMMIT on ${CHECKED:-no app}"
