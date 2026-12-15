#!/bin/sh
# Lands the reviewed release candidate: merges its release pull request as a
# merge commit (so the tested candidate commit stays in main's ancestry) and
# only when the pull request's head is exactly the tested sha. The driver posts
# the reviewer's approval; this script never approves. It does not push main.
# Replace the forge commands if your host is not GitHub.
# Usage: land.sh PR TESTED_SHA
set -eu
if [ "$#" -ne 2 ] || [ -z "$1" ] || [ -z "$2" ]; then
	echo "usage: land.sh PR TESTED_SHA" >&2
	exit 2
fi
pr=$1
sha=$2
head=$(gh pr view "$pr" --json headRefOid --jq .headRefOid)
if [ "$head" != "$sha" ]; then
	echo "land: pull request $pr head $head is not the tested sha $sha; not merging" >&2
	exit 1
fi
gh pr merge "$pr" --merge --match-head-commit "$sha"
