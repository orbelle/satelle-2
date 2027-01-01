#!/bin/sh
set -eu

[ $# -eq 0 ] || { echo "usage: real-size.sh" >&2; exit 2; }
lacks() {
	echo "neither passed nor failed: this machine lacks $1"
	exit 69
}
cd "$(dirname "$0")/.."
[ "$(uname -s)" = Linux ] || lacks "Linux"
for name in go taskset; do
	command -v "$name" > /dev/null || lacks "the program $name"
done
to=$(mktemp -d)
trap 'rm -rf "$to"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
CGO_ENABLED=0 go build -trimpath -o "$to/" ./cmd/satelle-server ./cmd/satelle-hub ./cmd/with-postgres || exit 70
code=0
REAL_SIZE_SAYS=$to/said REAL_SIZE_BUILT=$to "$to/with-postgres" go test -tags perf -count=1 -timeout 45m -v \
	-run '^TestTheBuiltServerBearsAFactoryOfRealSizeWithinItsLiveLimits$' ./cloud/web || code=$?
if [ -s "$to/said" ]; then
	read -r code line < "$to/said"
	echo "$line"
	exit "$code"
fi
[ "$code" -ne 69 ] || exit 69
echo "neither passed nor failed: the run broke off before it could judge satelle-server"
exit 70
