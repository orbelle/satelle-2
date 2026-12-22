#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start deploy "$@"
[ $# -eq 3 ] || refuse "reading the arguments" "usage: scripts/release/deploy.sh COMMIT TAG KIND"
TAG=$2
KIND=$3
APP=satelle-2-$KIND
REF=registry.fly.io/$APP:$COMMIT
ARCHIVE=satelle-2-$KIND-$COMMIT.oci.tar

skip() {
	say "$APP is skipped: $1. Its first deploy is satelle-2-infra's"
	exit 0
}

[ -n "${FLY_API_TOKEN:-}" ] || skip "its environment holds no FLY_API_TOKEN"
need gh docker flyctl curl jq sha256sum
cd "$SCRATCH"

machines() {
	flyctl machines list --app "$APP" --json >listed 2>refused || {
		grep -qi -e 'could not find app' -e 'app not found' refused && echo absent && return
		cat refused >&2
		return 1
	}
	jq -e '[.[]? | select(.state != "destroyed" and .state != "destroying")]' listed
}

settings() {
	flyctl config show --app "$APP" >shown || return 1
	jq -eS 'del(.build.image) | if .build == {} then del(.build) else . end' shown
}

pushed() { docker buildx imagetools inspect "$REF" --format '{{json .Manifest}}' 2>/dev/null | jq -er .digest; }

named() {
	curl -q -fsS --max-time 10 -H "Fly-Force-Instance-Id: $1" "https://$APP.fly.dev/healthz" >healthz || return 1
	jq -e --arg commit "$COMMIT" --arg machine "$1" '.commit == $commit and (.machine // $machine) == $machine' healthz >/dev/null || {
		echo "/healthz names commit $(jq -r '.commit // "none"' healthz) on machine $(jq -r '.machine // "unnamed"' healthz)" >&2
		return 1
	}
}

schema() {
	curl -q -sS --max-time 10 "https://$APP.fly.dev/healthz" >healthz 2>unread || : >healthz
	jq -e 'select(has("commit")) | if has("schema") then .schema elif .database == false then 0 else 1 end | select(. > 0)' healthz 2>/dev/null && return
	id=$(jq -r 'map(select(.state == "started"))[0].id // empty' before)
	[ -z "$id" ] || flyctl machine exec "$id" "/satelle-$KIND serve --addr 127.0.0.1:0" --app "$APP" --timeout 20 >asked 2>&1 || :
	sed -n 's/.*the schema cloud is at version \([1-9][0-9]*\),.*/\1/p' asked | grep . && return
	cat asked unread >&2
	[ -s unread ] || echo "/healthz names no database that answers" >&2
	return 1
}

try "listing the machines of $APP" machines
[ "$(cat out)" != absent ] || skip "Fly holds no such app"
cp out before
: >asked
[ "$(jq length before)" -gt 0 ] || skip "it has no machine yet"

try "downloading $RECORD of $TAG" gh release download "$TAG" --pattern "$RECORD" --clobber
[ "$(jq -r '.commit + " " + .version' "$RECORD")" = "$COMMIT $TAG" ] || refuse "reading $RECORD" "it is not the record of $TAG at $COMMIT"
want=$(jq -r --arg kind "$KIND" --arg archive "$ARCHIVE" '.images[] | select(.kind == $kind and .archive == $archive) | .sha256' "$RECORD")
try "downloading $ARCHIVE of $TAG" gh release download "$TAG" --pattern "$ARCHIVE" --clobber
got=$(sha256sum "$ARCHIVE")
[ "${got%% *}" = "$want" ] || refuse "checking $ARCHIVE" "its sha256 is ${got%% *}, not ${want:-named} in $RECORD"

try "signing in to registry.fly.io" flyctl auth docker
digest=$(pushed) || {
	try "loading $ARCHIVE" docker load --input "$ARCHIVE"
	loaded=$(sed -n -e 's/^Loaded image: //p' -e 's/^Loaded image ID: //p' out | tail -n 1)
	try "tagging $REF" docker tag "$loaded" "$REF"
	try "pushing $REF" docker push "$REF"
	digest=$(sed -n 's/.*digest: \(sha256:[0-9a-f]\{64\}\).*/\1/p' out | tail -n 1)
}
[ -n "$digest" ] || fail "pushing $REF" "the registry named no digest"
IMAGE=registry.fly.io/$APP@$digest

if jq -e --arg digest "$digest" 'all(.[]; .image_ref.digest == $digest or ((.config.image // "") | endswith("@" + $digest)))' before >/dev/null; then
	say "$APP already runs $IMAGE"
else
	if [ "$KIND" != site ]; then
		needs=$(jq -er '.schema | numbers' "$RECORD") || refuse "reading $RECORD" "it names no version of the schema"
		try "reading the version of the schema of $APP" schema
		at=$(cat out)
		[ "$at" -ge "$needs" ] || fail "swapping the image of $APP" "its database is at version $at of the schema and $TAG needs version $needs: satelle-2-infra runs \"Apply: --release $TAG $APP\", and then this job is run again"
	fi
	try "reading the configuration of $APP" settings
	cp out settings.before
	say "swapping the image of $APP to $IMAGE"
	try "swapping the image of $APP" flyctl deploy --app "$APP" --image "$IMAGE"
	try "reading the configuration of $APP" settings
	diff settings.before out >&2 || fail "swapping the image of $APP" "its configuration without the image changed"
fi

try "listing the machines of $APP" machines
jq -r '.[] | .id + " " + .state' out >after
[ -s after ] || fail "checking /healthz of $APP" "it has no machine after the swap"
while read -r id state; do
	case $state in
	stopped | suspended) try "starting machine $id of $APP" flyctl machine start "$id" --app "$APP" ;;
	esac
	(
		ATTEMPTS=${RELEASE_HEALTH_ATTEMPTS:-30}
		try "checking /healthz of machine $id of $APP" named "$id"
	)
	say "machine $id of $APP names $COMMIT"
done <after
say "$APP runs $TAG at $COMMIT"
