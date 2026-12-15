#!/bin/sh
# Merges the process-change pull request into the control branch. The apply
# station then runs satelle policy apply on that merged tip. This script does
# not apply policy and does not push main.
# Usage: land.sh PR
set -eu
if [ "$#" -ne 1 ] || [ -z "$1" ]; then
	echo "usage: land.sh PR" >&2
	exit 2
fi
gh pr merge "$1" --merge
