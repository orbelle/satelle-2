#!/bin/sh
set -eu
case "${SATELLE_PR_ACTION:-}" in
open)
	if gh pr view "$SATELLE_BRANCH" --json state -q .state 2>/dev/null | grep -qx OPEN; then
		gh pr edit "$SATELLE_BRANCH" --title "$SATELLE_PR_TITLE" --body-file "$SATELLE_PR_BODY"
	else
		gh pr create --head "$SATELLE_BRANCH" --base "$SATELLE_MAIN" --title "$SATELLE_PR_TITLE" --body-file "$SATELLE_PR_BODY"
	fi
	gh api --method POST "repos/{owner}/{repo}/statuses/$SATELLE_SHA" -f state="$SATELLE_STATUS_STATE" \
		-f context="$SATELLE_STATUS_CONTEXT" -f description="$SATELLE_STATUS_DESCRIPTION" >/dev/null
	;;
close)
	state=$(gh pr view "$SATELLE_BRANCH" --json state -q .state 2>/dev/null || echo NONE)
	if [ "$state" = OPEN ]; then
		gh pr close "$SATELLE_BRANCH" --comment "$(cat "$SATELLE_PR_BODY")"
	else
		echo "pull request for $SATELLE_BRANCH is $state; landed through $SATELLE_CANDIDATE at $SATELLE_LANDED"
	fi
	;;
*)
	echo "pr.sh: SATELLE_PR_ACTION must be open or close" >&2
	exit 2
	;;
esac
