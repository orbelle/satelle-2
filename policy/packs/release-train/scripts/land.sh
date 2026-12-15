#!/bin/sh
# Lands a tested release candidate locally: pushes exactly the tested
# candidate revision to the member's main as a fast-forward. Git itself
# refuses a push that is not a fast-forward; this script never forces, never
# merges on a forge and never needs a pull request. The driver runs it at the
# release station only after the candidate passed its gates on that exact
# revision and the remote main is still the candidate's base, and records
# the landing only when the remote main is the tested revision afterwards.
#
# Usage: land.sh SHA MAIN [REMOTE]   (the driver fills {sha} {main} {remote})
#
# Alternative for hosts whose branch protection demands a forge merge: open a
# release pull request from the candidate branch ({branch}) and merge it with
# the forge's CLI as the landing identity, only when its head is {sha}, for
# example on GitHub:
#   gh pr create --head "$SATELLE_BRANCH" --base "$2" --title "Release $SATELLE_ITEM" --body "Tested $1"
#   gh pr merge "$SATELLE_BRANCH" --merge --match-head-commit "$1"
# A merge commit is not the tested revision, so the driver records such a
# landing only when the new main contains the tested revision (it does with
# --merge, not with --squash or --rebase).
set -eu
if [ "$#" -lt 2 ] || [ -z "$1" ] || [ -z "$2" ]; then
	echo "usage: land.sh SHA MAIN [REMOTE]" >&2
	exit 2
fi
sha=$1
main=$2
remote=${3:-origin}
git fetch --quiet --no-tags "$remote" "refs/heads/$main"
current=$(git rev-parse --verify FETCH_HEAD)
if ! git merge-base --is-ancestor "$current" "$sha"; then
	echo "land: $sha is not a fast-forward of $remote/$main ($current); not pushing" >&2
	exit 1
fi
git push --porcelain --no-follow-tags "$remote" "$sha:refs/heads/$main"
