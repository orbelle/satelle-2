# 07 A reviewer's recorded verdict is cast as a forge vote by its review identity

## Description

As a factory owner whose forge requires an agent's review as a vote, I want the driver to cast each recorded reviewer
verdict on the story's pull request as that reviewer's own review identity, and never to record a person's approval
on their behalf, so that the forge counts the agent's review and its people's votes remain theirs.

SPEC 25.4.

## Acceptance criteria

1. Given a reviewer whose pool entry names review_identity and an approve verdict recorded on revision R of a forge-pr story, when the driver next sweeps, then it casts an approval as that identity bound to R (GitHub APPROVE with commit_id R; Azure DevOps vote 10 once the head is R) and records forge.vote.
2. Given a reject verdict, when cast, then GitHub receives REQUEST_CHANGES with the finding IDs and text and Azure DevOps vote -5 with one thread holding them.
3. Given a new presentation, when it is recorded, then the driver's own earlier vote is reset where the forge kept it.
4. Given a vote cast that fails, when it fails, then the verdict stands, the failure is a driver wait retried on the item's deadline, and no other identity is used.
5. Given a person's approval or rejection on the forge, when the forge gate reads it, then it appears only in the gate's evidence as text, and no approval, word, vote or principal is recorded for that person; a word or approval gate is not satisfied by it.
6. Given a review identity that is a member of a group a forge policy requires people from, when satelle doctor runs and the forge lets the identity read the group, then doctor reports it.
7. Given the implementation in satelle-2, when go test -race -count=1 ./... and go vet ./... run, then both pass.

## Depends on

06.

## Out of scope

Completing the pull request (08).
