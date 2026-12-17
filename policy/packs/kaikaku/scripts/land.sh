#!/bin/sh
set -eu
item=${1:-${SATELLE_ITEM:-}}
case $item in
'' | -* | *[!A-Za-z0-9_-]*)
	echo "usage: land.sh [ITEM] (or SATELLE_ITEM)" >&2
	exit 2
	;;
esac
branch="story/$item"
gh pr view "$branch" >/dev/null 2>&1 || gh pr create --head "$branch" --title "Process change $item" --body "satelle land $item"
gh pr merge "$branch" --merge
