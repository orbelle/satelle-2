#!/bin/sh
# Keeps the story's pull request on GitHub as a record, never as a vote.
# satelle serve runs it in the member checkout with SATELLE_PR_ACTION:
#   open   after the approve gate passed: opens or updates the pull request
#          for SATELLE_BRANCH with the approval record (SATELLE_PR_BODY) as
#          its body and posts the SATELLE_STATUS_CONTEXT commit status
#          (satelle/approval) on the exact approved revision SATELLE_SHA.
#   close  after the release train landed the candidate SATELLE_CANDIDATE
#          holding SATELLE_SHA: closes it as landed through that candidate.
# It requests no review, and Satelle reads no review or comment posted on the
# pull request. Replace the command if your host is not GitHub.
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
