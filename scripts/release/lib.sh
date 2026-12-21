set -eu

ROOT=$(CDPATH='' cd -- "$(dirname -- "$0")/../.." && pwd)
SERVER_APP=${RELEASE_SERVER_APP:-satelle-2-server}
SITE_APP=${RELEASE_SITE_APP:-satelle-2-site}
BOTH="$SERVER_APP and $SITE_APP"
REGISTRY=${RELEASE_REGISTRY:-registry.fly.io}
SERVER_URL=${RELEASE_SERVER_URL:-https://v2.satelle.dev}
SITE_URL=${RELEASE_SITE_URL:-https://satelle-2-site.fly.dev}
MAIN=${RELEASE_MAIN:-refs/remotes/origin/main}
INFISICAL_PROJECT_ID=${INFISICAL_PROJECT_ID:-abb2cc19-a3ef-41ad-a624-552d89dc441a}
INFISICAL_ENV=${INFISICAL_ENV:-prod}
INFISICAL_DOMAIN=${INFISICAL_DOMAIN:-https://app.infisical.com/api}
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
}

image() {
	printf '%s/%s:%s' "$REGISTRY" "$1" "$COMMIT"
}

built_value() {
	sed -n "s/^$1=//p" "$DIR/built" | head -n 1
}

require_built() {
	[ -f "$DIR/built" ] || refuse "reading the build" "$BOTH" "$DIR/built is missing: run scripts/release/build.sh $COMMIT first"
	[ "$(built_value commit)" = "$COMMIT" ] || refuse "reading the build" "$BOTH" "$DIR/built is not the build of $COMMIT"
}
