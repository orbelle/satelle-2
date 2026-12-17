# 06 The forge gate passes only on the forge's approval of the presented revision

## Description

As a factory owner whose repositories are protected by their forge, I want a check gate that passes only when the
forge's policies pass for the presented revision, returns real rejections, holds on what is not Satelle's to fix and
waits on anything pending or unreachable, so that the forge stays the authority and an outage never passes a story.

SPEC 25.3 (its result, waking and evidence).

## Acceptance criteria

1. Given a gate with builtin forge on a forge-pr story's station, when the forge reports the pull request published with head at the revision, every blocking policy approved, every required and named check succeeded and mergeability clean, then the gate passes; at the land station it also needs main protected and CanBypass false.
2. Given a failed required or named check, a rejecting vote, a rejected blocking policy or conflicts, when the gate runs, then it fails with the finding forge-check, forge-vote-rejected, forge-policy or forge-conflict and the item returns along the station's return, counting a round; given behind, then it returns with no round.
3. Given a head that is not the revision, a pull request closed outside Satelle, an unprotected main or an identity that may bypass, when the gate runs, then the item holds with forge-head, forge-closed, forge-unprotected or forge-bypass.
4. Given anything pending, when the gate runs, then the result is wait with no round, read again at the item's deadline (30 s doubling to 10 minutes, 20 per cent jitter, reset on a new presentation); past the gate's timeout the item holds with the pending list.
5. Given forge.Unavailable, when the gate runs, then the result is wait, never pass, bounded as 12.2 bounds infrastructure; a credential or not-found cause raises one andon request naming the identity.
6. Given 100 forge-pr items and none waiting on a forge gate, when ten minutes pass, then no forge request is made.
7. Given a gate result, when recorded, then its evidence blob holds the state as read, with voters as text only.
8. Given the implementation in satelle-2, when go test -race -count=1 ./... and go vet ./... run, then both pass.

## Depends on

05.

## Out of scope

Casting votes (07). Completing (08).
