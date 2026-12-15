#!/bin/sh
# Opens or updates the pull request for the story branch in the current
# worktree. Replace the command if your host is not GitHub.
set -eu
branch=$(git branch --show-current)
git push -u origin "$branch"
gh pr view "$branch" >/dev/null 2>&1 || gh pr create --fill --head "$branch"
