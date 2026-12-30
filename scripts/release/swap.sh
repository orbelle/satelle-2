#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
PROG=swap
[ $# -ge 2 ] && [ $# -le 3 ] || refuse "reading the arguments" "usage: scripts/release/swap.sh server|hub TAG [WAY_BACK]"
KIND=$1
TAG=$2
WAY_BACK=${3:-}
case " $KINDS " in
*" $KIND "*) ;;
*) refuse "reading the arguments" "'$KIND' is none of $KINDS" ;;
esac
[ "${GITHUB_REF:-}" = refs/heads/main ] || refuse "swapping an image" "it is done from the branch main, not from '${GITHUB_REF:-no ref}'"
for name in FLY_API_TOKEN FLY_APP FLY_ORG PUBLIC_ADDRESS; do
	eval "[ -n \"\${$name:-}\" ]" || refuse "reading the environment" "it gives no $name"
done
printf '%s\n' "$TAG" | grep -Eqx 'v[0-9]+\.[0-9]+\.[0-9]+' || refuse "reading the release" "'$TAG' is not vX.Y.Z"
[ -z "$WAY_BACK" ] || [ "$WAY_BACK" = "$TAG" ] || refuse "reading the release" "the way back names '$WAY_BACK', not $TAG"
need curl gh jq sha256sum skopeo flyctl
REGISTRY=registry.fly.io
scratch
mkdir "$SCRATCH/empty" "$SCRATCH/home"
cd "$SCRATCH"
export REGISTRY_AUTH_FILE="$SCRATCH/auth.json"

fly() {
	code=0
	(cd "$SCRATCH/empty" && HOME=$SCRATCH/home FLY_NO_UPDATE_CHECK=1 flyctl "$@") >"$SCRATCH/said" 2>/dev/null </dev/null || code=$?
	[ "$code" = 0 ] || fail "flyctl $*" "it ended with $code, and its output is kept out of this log: the releases and the logs of $FLY_APP at Fly show the cause"
}

ask() { jq -r "$@" 2>/dev/null || fail "reading $FLY_APP at Fly" "the answer is not of the form that is expected"; }

look() {
	fly config show --app "$FLY_APP"
	cp said config
	fly machines list --app "$FLY_APP" --json
	cp said machines
	ask -n --slurpfile app config --slurpfile machines machines '
		def leaves: . as $of | [paths(type != "object" and type != "array") as $p | {key: ($p | map(tostring) | join(".")), value: ($of | getpath($p))}] | from_entries;
		{settings: ($app[0] | del(.build.image) | leaves)}
		+ ([$machines[0][] | {key: "machine \(.id)", value: ({region, config: (.config
			| del(.image, .metadata.fly_release_id, .metadata.fly_release_version, .metadata.fly_flyctl_version, .metadata.fly_flyctl_deploy_update_id))} | leaves)}] | from_entries)' >"$1"
}

compare() {
	look after
	changed=$(ask -n --slurpfile was before --slurpfile is after '
		$was[0] as $was | $is[0] as $is | [$was + $is | keys[] as $k
		| if $is[$k] == null then "\($k) is gone"
		elif $was[$k] == null then "\($k) is new"
		else $was[$k] + $is[$k] | keys[] | select($was[$k][.] != $is[$k][.]) | "\($k): \(.)"
		end] | join(", ")')
	[ -z "$changed" ] || fail "comparing $FLY_APP with what it was before" "more than the image differs: $changed"
}

healthz() { curl -q -sS --fail-with-body --max-time 10 -H "Fly-Force-Instance-Id: $1" "${PUBLIC_ADDRESS%/}/healthz"; }

version() {
	healthz "$1" >health || true
	jq -er --arg id "$1" 'select(.machine == $id) | "v" + (.version | ltrimstr("v")) | select(test("^v[0-9]+\\.[0-9]+\\.[0-9]+$"))' health 2>/dev/null && return
	echo "/healthz of machine $1 names no release" >&2
	return 1
}

well() {
	healthz "$1" >health &&
		jq -e --arg id "$1" --arg commit "$COMMIT" '.machine == $id and .commit == $commit and .database == true' health >/dev/null 2>&1 && return
	named=$(jq -r '"machine \(.machine), commit \(.commit) and database \(.database)"' health 2>/dev/null) || named=''
	echo "/healthz of machine $1 names ${named:-nothing}, not commit $COMMIT and a database that answers" >&2
	return 1
}

among() { printf '%s\n' "$2" | grep -Fqx -- "$1"; }

signin() { printf '%s\n' "$FLY_API_TOKEN" | skopeo login "$REGISTRY" --username x --password-stdin; }

draft=$(gh release view "$TAG" --json isDraft --jq .isDraft 2>/dev/null) || refuse "reading the release" "$TAG is no release of $GH_REPO that gh can read"
[ "$draft" = false ] || refuse "reading the release" "$TAG is not published"
try "downloading $RECORD of $TAG" gh release download "$TAG" --pattern "$RECORD" --clobber
[ "$(jq -r .version "$RECORD")" = "$TAG" ] || refuse "reading $RECORD" "it is not the record of $TAG"
COMMIT=$(jq -r .commit "$RECORD")
try "reading the commit of $TAG" gh api "repos/$GH_REPO/commits/tags/$TAG" --jq .sha
[ "$(cat out)" = "$COMMIT" ] || refuse "reading $RECORD" "it names commit $COMMIT, and the tag $TAG is at $(cat out)"
jq -r --arg kind "$KIND" '.images[] | select(.kind == $kind) | "\(.archive) \(.sha256) \(.digest)"' "$RECORD" >image
read -r ARCHIVE SUM DIGEST <image || refuse "reading $RECORD" "it names no image of the $KIND"
try "downloading $ARCHIVE of $TAG" gh release download "$TAG" --pattern "$ARCHIVE" --clobber
got=$(sha256sum "$ARCHIVE")
[ "${got%% *}" = "$SUM" ] || refuse "checking $ARCHIVE" "its sha256 is ${got%% *}, not $SUM"

fly status --app "$FLY_APP" --json
org=$(ask '.Organization | .Slug // .slug // ""' said)
[ "$org" = "$FLY_ORG" ] || refuse "reading $FLY_APP" "it is not in the organisation that FLY_ORG names"
look before
ids=$(ask 'sort_by(.state != "stopped") | .[].id' machines)
[ -n "$ids" ] || refuse "reading $FLY_APP" "it has no machine, and its first deployment is not made here"
odd=$(ask '[.[] | select((.state != "started" and .state != "stopped") or .host_status != "ok") | .id] | join(", ")' machines)
[ -z "$odd" ] || refuse "reading $FLY_APP" "neither started nor stopped, or on hardware that does not answer: $odd"
[ "$(ask '.deploy.strategy // "rolling"' config)" = rolling ] || refuse "reading $FLY_APP" "the strategy of its last release is not rolling"
sized=$(ask --slurpfile app config '
	def mb: tostring | ascii_downcase | capture("^(?<n>[0-9]+) ?(?<unit>mb|gb)?$") | (.n | tonumber) * (if .unit == "gb" then 1024 else 1 end);
	($app[0].vm // []) as $vm | . as $machines
	| $vm == [] or ([$vm[] | select(keys - ["cpu_kind", "cpus", "memory", "memory_mb"] == []) | [.cpu_kind, .cpus, (.memory // .memory_mb | mb)]] as $sizes
		| ($sizes | length) == 1 and ($vm | length) == 1 and all($machines[]; [.config.guest | .cpu_kind, .cpus, .memory_mb] == $sizes[0]))' machines)
[ "$sized" = true ] || refuse "reading $FLY_APP" "the size in its last release is not shown to be that of each machine, so a deployment could change it"
running=$(ask '.[] | select(.state == "started") | .id' machines)
asleep=$(ask '.[] | select(.state == "stopped") | .id' machines)
left=$(ask --arg digest "$DIGEST" '.[] | select((((.config.image // "") | capture("@(?<is>sha256:[0-9a-f]{64})$").is) // .image_ref.digest) != $digest) | .id' machines)

if [ -z "$left" ]; then
	for id in $running; do
		try "asking machine $id of $FLY_APP" well "$id"
	done
	say "$FLY_APP already runs $TAG at $COMMIT: nothing was changed"
	exit 0
fi

: >versions
for id in $running; do
	(try "reading the release of machine $id" version "$id") && cat out >>versions
done
live=$(sort -V versions | tail -n 1)
if [ -z "$WAY_BACK" ]; then
	[ -n "$live" ] || refuse "swapping to $TAG" "no machine of $FLY_APP names its release, so $TAG may be older: give it as the way back too"
	[ "$(printf '%s\n' "$live" "$TAG" | sort -V | tail -n 1)" = "$TAG" ] || refuse "swapping to $TAG" "$FLY_APP runs $live, which is newer: to go back, give $TAG as the way back too"
fi

try "signing in to $REGISTRY" signin
try "pushing the image of $TAG" skopeo copy --preserve-digests "oci-archive:$ARCHIVE" "docker://$REGISTRY/$FLY_APP:$COMMIT"
say "$FLY_APP goes from ${live:-a release that is not known} to $TAG"
for id in $ids; do
	if among "$id" "$left"; then
		say "machine $id gets the image of $TAG"
		fly deploy --app "$FLY_APP" --image "$REGISTRY/$FLY_APP@$DIGEST" --only-machines "$id" --update-only --ha=false --deploy-retries 0 --yes
	fi
	! among "$id" "$asleep" || fly machine start "$id" --app "$FLY_APP"
	try "asking machine $id of $FLY_APP" well "$id"
	compare
done
for id in $asleep; do
	fly machine stop "$id" --app "$FLY_APP"
done
compare
say "$FLY_APP runs $TAG at $COMMIT"
