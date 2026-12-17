#!/bin/sh
# satelle-upgrade-guard: the rollback guard of satelle serve's binary
# upgrade (SPEC 22.1 decision 5; satelle help release, INSTALL CONTRACT).
# POSIX sh only: it runs none of satelle's code, so a build that panics in
# init, rejects its flags, cannot read the attempt file or hangs is replaced
# all the same. The install contract places it beside the binary as
# satelle-upgrade-guard; the user unit runs it (docs/RUN.md):
#
#   ExecStopPost=.../satelle-upgrade-guard stopped .../.satelle/runtime/driver-upgrade.json
#       a service stop while an attempt is pending records the exit status
#       the service reports ($SERVICE_RESULT, $EXIT_CODE, $EXIT_STATUS);
#   ExecStartPre=.../satelle-upgrade-guard start .../.satelle/runtime/driver-upgrade.json
#       a service start that finds the attempt still pending means the new
#       build died in its health window (a re-execution is no service
#       start): the guard copies the previous build (prev, satelle.prev)
#       over the executable (path) and marks the attempt rolled-back. The
#       restored serve records driver.rolled-back and removes the file.
#
# Anything but a pending attempt is left alone. The guard always exits 0,
# so serve starts: restored, or, when no previous build can be restored,
# the new build with the attempt marked unrestorable (serve reports it).
set -u

mode=${1:-}
file=${2:-}
if [ -z "$mode" ] || [ -z "$file" ]; then
	echo "usage: satelle-upgrade-guard start|stopped DRIVER-UPGRADE-JSON" >&2
	exit 2
fi
[ -f "$file" ] || exit 0

# field NAME prints the string field NAME of the attempt file, which serve
# writes one field per line ("  \"name\": \"value\",").
field() {
	sed -n "s/^  \"$1\": \"\\(.*\\)\",\\{0,1\\}\$/\\1/p" "$file" | head -n 1
}

# setfield NAME VALUE rewrites one string field, atomically.
setfield() {
	value=$(printf '%s' "$2" | tr -cd 'A-Za-z0-9 :._/()-')
	tmp="$file.guard.$$"
	if sed "s|^  \"$1\": \".*\"\\(,\\{0,1\\}\\)\$|  \"$1\": \"$value\"\\1|" "$file" >"$tmp"; then
		mv -f "$tmp" "$file"
	else
		rm -f "$tmp"
		return 1
	fi
}

[ "$(field state)" = pending ] || exit 0

case $mode in
stopped)
	setfield status "${SERVICE_RESULT:-unknown}: ${EXIT_CODE:-unknown} ${EXIT_STATUS:-unknown}"
	exit 0
	;;
start)
	path=$(field path)
	prev=$(field prev)
	to=$(field to)
	if [ -z "$path" ] || [ -z "$prev" ] || [ ! -f "$prev" ]; then
		echo "satelle-upgrade-guard: the upgrade attempt in $file is unsettled but no previous build ($prev) can be restored; the new build starts unguarded" >&2
		setfield reason "no previous build at $prev"
		setfield state unrestorable
		exit 0
	fi
	tmp="$path.guard.$$"
	if ! { cp "$prev" "$tmp" && chmod 755 "$tmp" && mv -f "$tmp" "$path"; }; then
		rm -f "$tmp"
		echo "satelle-upgrade-guard: restoring $prev to $path failed; the new build starts unguarded" >&2
		setfield reason "restoring $prev to $path failed"
		setfield state unrestorable
		exit 0
	fi
	[ -n "$(field status)" ] || setfield status "unknown: no exit status was recorded (the unit runs no ExecStopPost guard)"
	setfield state rolled-back
	printf 'satelle-upgrade-guard: the build %.12s did not complete its health window; restored %s to %s\n' "$to" "$prev" "$path" >&2
	exit 0
	;;
*)
	echo "usage: satelle-upgrade-guard start|stopped DRIVER-UPGRADE-JSON" >&2
	exit 2
	;;
esac
