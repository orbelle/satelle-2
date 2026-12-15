#!/bin/sh
# Lands an approved pull request: merges it, never pushes the control branch.
# Replace the command if your host is not GitHub. Usage: land.sh PR
set -eu
gh pr merge "$1" --squash --delete-branch
