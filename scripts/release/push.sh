#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start push "$@"
[ $# -eq 3 ] || refuse "reading the arguments" "usage: scripts/release/push.sh COMMIT TAG SHA256"
TAG=$2
SUM=$3
ARCHIVE=satelle-2-worker-$COMMIT.oci.tar
need gh jq sha256sum skopeo
cd "$SCRATCH"
export REGISTRY_AUTH_FILE="$SCRATCH/auth.json"

signin() { printf '%s\n' "$GH_TOKEN" | skopeo login ghcr.io --username "$GITHUB_ACTOR" --password-stdin; }

try "downloading $RECORD of $TAG" gh release download "$TAG" --pattern "$RECORD" --clobber
[ "$(jq -r '.commit + " " + .version' "$RECORD")" = "$COMMIT $TAG" ] || refuse "reading $RECORD" "it is not the record of $TAG at $COMMIT"
named=$(jq -r --arg archive "$ARCHIVE" '.images[] | select(.archive == $archive) | .sha256 + " " + .digest' "$RECORD")
want=${named#* }
[ "${named% *}" = "$SUM" ] || refuse "reading $RECORD" "it names sha256 ${named% *} for $ARCHIVE, not $SUM"
try "downloading $ARCHIVE of $TAG" gh release download "$TAG" --pattern "$ARCHIVE" --clobber
got=$(sha256sum "$ARCHIVE")
[ "${got%% *}" = "$SUM" ] || refuse "checking $ARCHIVE" "its sha256 is ${got%% *}, not $SUM"

try "signing in to ghcr.io" signin
for name in "$COMMIT" "$TAG"; do
	ref=$WORKER_IMAGE:$name
	try "pushing $ref" skopeo copy --preserve-digests "oci-archive:$ARCHIVE" "docker://$ref"
	try "reading $ref" skopeo inspect --raw "docker://$ref"
	got=$(sha256sum out)
	[ "sha256:${got%% *}" = "$want" ] || fail "checking $ref" "its digest is sha256:${got%% *}, not $want"
	say "pushed $ref@$want"
done
