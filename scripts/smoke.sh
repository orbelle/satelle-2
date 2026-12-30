#!/bin/sh
set -eu

cd "$(dirname "$0")/.."
to=$(mktemp -d)
trap 'rm -rf "$to"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
env -u SATELLE_TEST_CHECK_KEY go build -o "$to/smoke" ./cmd/smoke || exit 70
code=0
"$to/smoke" "$@" || code=$?
exit "$code"
