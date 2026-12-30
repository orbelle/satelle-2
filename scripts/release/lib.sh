set -eu

ROOT=$(CDPATH='' cd -- "$(dirname -- "$0")/../.." && pwd)
BRANCH=${RELEASE_BRANCH:-main}
GH_REPO=${GH_REPO:-orbelle/satelle-2}
export GH_REPO
WORKER_IMAGE=ghcr.io/$GH_REPO-worker
ATTEMPTS=${RELEASE_ATTEMPTS:-4}
WAIT=${RELEASE_WAIT:-10}
KINDS='server hub'
IMAGES="$KINDS worker"
RECORD=release.json
SCRATCH=''

fail() {
	printf 'release %s: %s failed: %s\n' "$PROG" "$1" "$2" >&2
	exit 1
}

refuse() {
	printf 'release %s: %s refused: %s\n' "$PROG" "$1" "$2" >&2
	exit 1
}

say() { printf 'release %s: %s\n' "$PROG" "$*"; }

reason() {
	line=$(grep -v -e '^exit status [0-9]*$' -e '^[[:space:]]*$' "$1" | tail -n 1 | tr -d '\r')
	printf '%s' "${line:-no output}"
}

cleanup() { [ -z "$SCRATCH" ] || rm -rf "$SCRATCH"; }

need() {
	for tool; do
		command -v "$tool" >/dev/null 2>&1 || refuse "checking the tools" "$tool is not installed"
	done
}

try() {
	step=$1
	shift
	tried=1
	until "$@" >"$SCRATCH/out" 2>"$SCRATCH/err" </dev/null; do
		[ "$tried" -lt "$ATTEMPTS" ] || {
			cat "$SCRATCH/out" "$SCRATCH/err" >&2
			fail "$step" "$(reason "$SCRATCH/err"), after $tried attempts"
		}
		say "$step is tried again: $(reason "$SCRATCH/err")"
		tried=$((tried + 1))
		sleep "$WAIT"
	done
}

scratch() {
	SCRATCH=$(mktemp -d "${TMPDIR:-/tmp}/satelle-2-release.XXXXXX")
	trap cleanup EXIT
	trap 'exit 1' HUP INT TERM
}

start() {
	PROG=$1
	COMMIT=${2:-}
	case $COMMIT in
	*[!0-9a-f]*) refuse "reading the commit" "$COMMIT is not a full 40-hex commit" ;;
	esac
	[ ${#COMMIT} -eq 40 ] || refuse "reading the commit" "'$COMMIT' is not a full 40-hex commit"
	scratch
}

build_dir() {
	DIR=${RELEASE_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/satelle-2-release/$COMMIT}
	case $DIR in
	/*) ;;
	*) DIR=$PWD/$DIR ;;
	esac
}

check_build() {
	[ "$(jq -r .commit "$DIR/$RECORD")" = "$COMMIT" ] || refuse "reading $RECORD" "$DIR/$RECORD is not the build of $COMMIT"
	TAG=$(jq -r .version "$DIR/$RECORD")
	printf '%s\n' "$TAG" | grep -Eqx 'v[0-9]+\.[0-9]+\.[0-9]+' || refuse "reading $RECORD" "$DIR/$RECORD names version $TAG, not vX.Y.Z"
	[ "$(jq -r '[.images[].kind] | join(" ")' "$DIR/$RECORD")" = "$IMAGES" ] || refuse "reading $RECORD" "$DIR/$RECORD does not name the images $IMAGES"
	cp "$DIR/SHA256SUMS" "$SCRATCH/sums" || refuse "checking the files" "$DIR holds no SHA256SUMS"
	jq -r '.images[] | .sha256 + "  " + .archive' "$DIR/$RECORD" >>"$SCRATCH/sums"
	(cd "$DIR" && sha256sum --check --strict --quiet "$SCRATCH/sums") >"$SCRATCH/out" 2>/dev/null ||
		refuse "checking the files" "$(head -n 1 "$SCRATCH/out"): it does not match its sha256 in $DIR"
	(cd "$DIR" && sha256sum SHA256SUMS "$RECORD") >>"$SCRATCH/sums"
}
