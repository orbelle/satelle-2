#!/bin/sh
# The reference install contract of a member that builds Satelle (SPEC 22.1
# decision 5; satelle help release, INSTALL CONTRACT). A release workflow's
# post-land station runs it after land:
#
#   install = { action = "run", command = "install", settle = "upgrade", rounds = 2, next = "done" }
#   [members.satelle.commands]
#   install = "sh scripts/install-landed.sh {sha}"
#
# in the member checkout, with SATELLE_CONTROL (the control checkout) and
# SATELLE_DRIVER_BIN (the executable satelle serve runs) set by the train.
# It
#   1. refuses while an upgrade attempt is unsettled (the control
#      checkout's .satelle/runtime/driver-upgrade.json exists), so
#      satelle.prev is never replaced by a build that has not passed its
#      health window;
#   2. builds the landed revision in a clean detached checkout into a
#      staging path beside the executable (SATELLE_BUILD, run with the
#      staging path as $1, overrides "go build -o $1 ./cmd/satelle");
#   3. runs the staged binary's serve --self-test in the control checkout;
#   4. places the landed revision's scripts/upgrade-guard.sh beside the
#      executable as satelle-upgrade-guard;
#   5. keeps the running binary as satelle.prev and renames the staged one
#      into place (satelle serve, with [driver] reload = ["binary"], then
#      re-executes into it between sweeps).
set -eu

sha=${1:?usage: install-landed.sh SHA}
control=${SATELLE_CONTROL:?SATELLE_CONTROL names the control checkout}
bin=${SATELLE_DRIVER_BIN:-$HOME/.local/bin/satelle}
attempt="$control/.satelle/runtime/driver-upgrade.json"
dir=$(dirname "$bin")

if [ -e "$attempt" ]; then
	state=$(sed -n 's/^  "state": "\(.*\)",\{0,1\}$/\1/p' "$attempt" | head -n 1)
	to=$(sed -n 's/^  "to": "\(.*\)",\{0,1\}$/\1/p' "$attempt" | head -n 1)
	printf 'install: refused: the upgrade attempt %s (%s, to %.12s) is unsettled; %s is not replaced until satelle serve records driver.upgraded or driver.rolled-back for it (satelle doctor reports it)\n' \
		"$attempt" "${state:-unreadable}" "$to" "$bin.prev" >&2
	exit 3
fi

work=$(mktemp -d)
staged="$dir/.satelle.staged.$$"
cleanup() {
	git worktree remove --force "$work/src" >/dev/null 2>&1 || true
	rm -rf "$work"
	rm -f "$staged"
}
trap cleanup EXIT

git worktree add --quiet --detach "$work/src" "$sha"
(cd "$work/src" && sh -c "${SATELLE_BUILD:-go build -o \"\$1\" ./cmd/satelle}" install "$staged")
[ -x "$staged" ] || { echo "install: the build left no executable at $staged" >&2; exit 4; }

if ! (cd "$control" && "$staged" serve --self-test); then
	echo "install: the staged build of $sha failed serve --self-test; nothing is installed" >&2
	exit 5
fi

cp "$work/src/scripts/upgrade-guard.sh" "$dir/satelle-upgrade-guard.new"
chmod 755 "$dir/satelle-upgrade-guard.new"
mv -f "$dir/satelle-upgrade-guard.new" "$dir/satelle-upgrade-guard"

if [ -f "$bin" ]; then
	cp "$bin" "$bin.prev.new"
	chmod 755 "$bin.prev.new"
	mv -f "$bin.prev.new" "$bin.prev"
fi
mv -f "$staged" "$bin"
echo "install: installed $sha at $bin (previous build kept as $bin.prev)"
