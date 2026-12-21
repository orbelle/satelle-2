set -eu

ROOT=$(CDPATH='' cd -- "$(dirname -- "$0")/../.." && pwd)
SERVER_APP=${RELEASE_SERVER_APP:-satelle-2-server}
SITE_APP=${RELEASE_SITE_APP:-satelle-2-site}
SERVER_URL=${RELEASE_SERVER_URL:-https://v2.satelle.dev}
SITE_URL=${RELEASE_SITE_URL:-https://satelle-2-site.fly.dev}
REGISTRY=${RELEASE_REGISTRY:-}
REMOTE=${RELEASE_REMOTE:-origin}
BOTH="$SERVER_APP and $SITE_APP"
MAIN=${RELEASE_MAIN:-refs/remotes/origin/main}
GH_REPO=${GH_REPO:-orbelle/satelle-2}
RECORD=release.json
SCRATCH=''

fail() {
	printf '%s: %s failed for %s: %s\n' "$PROG" "$1" "$2" "$3" >&2
	exit 1
}

refuse() {
	printf '%s: %s refused for %s: %s\n' "$PROG" "$1" "$2" "$3" >&2
	exit 1
}

say() { printf '%s: %s\n' "$PROG" "$*"; }

last_line() {
	if [ -s "$1" ]; then
		tail -n 1 "$1" | tr -d '\r'
	else
		printf 'no output'
	fi
}

cleanup() {
	if [ -n "$SCRATCH" ]; then
		rm -rf "$SCRATCH"
	fi
}

scratch() {
	SCRATCH=$(mktemp -d "${TMPDIR:-/tmp}/satelle-2-release.XXXXXX")
	trap cleanup EXIT
	trap 'exit 1' HUP INT TERM
}

need_tool() {
	command -v "$1" >/dev/null 2>&1 || refuse "$2" "$3" "$1 is not installed"
}

start() {
	PROG="release $1"
	[ $# -eq 2 ] || refuse "reading the arguments" "$BOTH" "usage: scripts/release/$1.sh COMMIT"
	COMMIT=$2
	case $COMMIT in
	*[!0-9a-f]*) refuse "reading the commit" "$BOTH" "$COMMIT is not a full 40-hex commit" ;;
	esac
	[ ${#COMMIT} -eq 40 ] || refuse "reading the commit" "$BOTH" "$COMMIT is not a full 40-hex commit"
	DIR=${RELEASE_DIR:-${TMPDIR:-/tmp}/satelle-2-release/$COMMIT}
	export GH_REPO
}

check_commit() {
	git -C "$ROOT" cat-file -e "$COMMIT^{commit}" 2>/dev/null || refuse "checking the commit" "$BOTH" "$COMMIT is not a commit of $ROOT"
	git -C "$ROOT" rev-parse -q --verify "$MAIN^{commit}" >/dev/null || refuse "checking the commit" "$BOTH" "$MAIN is not a ref of $ROOT"
	git -C "$ROOT" merge-base --is-ancestor "$COMMIT" "$MAIN" || refuse "checking the commit" "$BOTH" "$COMMIT is not a commit of $MAIN"
}

record_value() {
	jq -er "$1" "$DIR/$RECORD" 2>/dev/null
}

require_record() {
	[ -f "$DIR/$RECORD" ] || refuse "reading the release record" "$BOTH" "$DIR/$RECORD is missing: run scripts/release/build.sh $COMMIT first"
	[ "$(record_value .commit || true)" = "$COMMIT" ] || refuse "reading the release record" "$BOTH" "$DIR/$RECORD is not the build of $COMMIT"
	TAG=$(record_value .version) || refuse "reading the release record" "$BOTH" "$DIR/$RECORD names no version"
	printf '%s\n' "$TAG" | grep -Eqx 'v[0-9]+\.[0-9]+\.[0-9]+' || refuse "reading the release record" "$BOTH" "$DIR/$RECORD names version $TAG, not vX.Y.Z"
}
