#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start tag "$@"

need_tool git "checking the tools" "$BOTH"
need_tool jq "checking the tools" "$BOTH"
require_record
check_commit
scratch
git -C "$ROOT" ls-remote --tags "$REMOTE" "refs/tags/$TAG" "refs/tags/$TAG^{}" >"$SCRATCH/remote" 2>"$SCRATCH/remote.log" ||
	fail "reading $REMOTE's tags" "$BOTH" "$(last_line "$SCRATCH/remote.log")"
at=$(sed -n "s|^\([0-9a-f]*\)[[:space:]]*refs/tags/$TAG^{}\$|\1|p" "$SCRATCH/remote")
[ -n "$at" ] || at=$(sed -n "s|^\([0-9a-f]*\)[[:space:]]*refs/tags/$TAG\$|\1|p" "$SCRATCH/remote")
if [ -n "$at" ]; then
	[ "$at" = "$COMMIT" ] || refuse "tagging $TAG" "$BOTH" "$TAG already exists on $REMOTE at $at, not $COMMIT"
	say "$TAG is already on $REMOTE at $COMMIT"
else
	say "pushing $TAG at $COMMIT to $REMOTE"
	git -C "$ROOT" push --quiet "$REMOTE" "$COMMIT:refs/tags/$TAG" >"$SCRATCH/push.log" 2>&1 ||
		fail "tagging $TAG" "$BOTH" "$(last_line "$SCRATCH/push.log")"
fi
printf 'tag=%s\ncommit=%s\n' "$TAG" "$COMMIT" >"$DIR/tagged"
say "tagged $TAG at $COMMIT: GitHub builds and publishes the CLI release"
