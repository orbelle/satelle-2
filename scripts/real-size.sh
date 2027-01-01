#!/bin/sh
set -eu

usage() {
	echo 'usage: real-size.sh [--from COMMIT] [active | stories | machines | status | story | request]' >&2
	exit 2
}
lacks() {
	echo "neither passed nor failed: this machine lacks $1"
	exit 69
}
from=
if [ "${1:-}" = --from ]; then
	[ -n "${2:-}" ] || usage
	from=$2
	shift 2
fi
[ $# -le 1 ] || usage
case "${1:-}" in
"") page= ;;
active) page=Active ;;
stories) page=Stories ;;
machines) page=Machines ;;
status) page=Status ;;
story) page="an open story" ;;
request) page="a finished request" ;;
*) usage ;;
esac
cd "$(dirname "$0")/.."
[ "$(uname -s)" = Linux ] || lacks "Linux"
for name in go taskset git tar; do
	command -v "$name" > /dev/null || lacks "the program $name"
done
release() { git describe --tags --abbrev=0 --match 'v[0-9]*' "$1" 2> /dev/null; }
if [ -z "$from" ]; then
	from=$(release HEAD) || lacks "the tag of a release before this checkout"
	if [ "$(git rev-parse "$from^{commit}")" = "$(git rev-parse HEAD)" ]; then
		from=$(release HEAD^) || lacks "the tag of a release before this checkout"
	fi
fi
git rev-parse --quiet --verify "$from^{commit}" > /dev/null || lacks "the commit $from"
to=$(mktemp -d)
trap 'rm -rf "$to"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
echo "the release before is $from"
mkdir "$to/source" "$to/before"
git archive -o "$to/source.tar" "$from"
tar -xf "$to/source.tar" -C "$to/source"
(cd "$to/source" && CGO_ENABLED=0 go build -trimpath -o "$to/before/" ./cmd/satelle-server ./cmd/satelle-hub) || exit 70
CGO_ENABLED=0 go build -trimpath -o "$to/" ./cmd/satelle-server ./cmd/satelle-hub ./cmd/with-postgres || exit 70
code=0
REAL_SIZE_SAYS=$to/said REAL_SIZE_BUILT=$to REAL_SIZE_BEFORE=$to/before REAL_SIZE_PAGE=$page "$to/with-postgres" go test -tags perf -count=1 -timeout 45m -v \
	-run '^TestTheBuiltServerBearsAFactoryOfRealSizeWithinItsLiveLimits$' ./cloud/web || code=$?
if [ -s "$to/said" ]; then
	read -r code line < "$to/said"
	echo "$line"
	exit "$code"
fi
[ "$code" -ne 69 ] || exit 69
echo "neither passed nor failed: the run broke off before it could judge satelle-server"
exit 70
