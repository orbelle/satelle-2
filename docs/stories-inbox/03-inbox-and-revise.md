# 03 Stories wait in the inbox until placed, and can be revised there

## Description

As a person raising stories (or their intake agent), I want a submitted story to wait in the factory's inbox, where
I can revise it with satelle story revise, until its revision passes the start gates and nobody has parked it, so
that a story can be corrected before work starts and never changes after it is placed.

SPEC 22.6 decisions 4 to 7; section 11; help topic stories. Carries improve-09's amendment.

## Acceptance criteria

1. Given an applied policy and a story file whose revision passes its workflow's fields-only start gates, when `satelle story new FILE` runs, then the story is recorded submitted and placed in the same transaction, as today, with item.place minting the criteria IDs and digests.
2. Given `satelle story new --park FILE`, when it runs, then the story is recorded submitted and parked, has no station, workflow version or criteria IDs, and `satelle story list --state inbox` lists it as parked; and given `satelle unpark ID`, when it runs, then the start gates run on the current revision and the story is placed if they pass.
3. Given an inbox story and a file carrying its id with changed content, when `satelle story revise FILE --why REASON` runs under a person's sign-in with role intake or operator, then story.revise records the actor, reason, revision number, previous and new content digests and the new fields digest, stores the previous body as a blob named on the event, and runs the start gates on the new revision, placing the story if they pass and it is not parked.
4. Given a placed story, when story.revise is sent, then the hub refuses it with the message "acceptance is frozen once placed; raise a new story and cancel this one with satelle story cancel ID --superseded-by NEW" and records nothing.
5. Given story.revise from the driver principal or a lease credential, when sent, then the hub refuses it with 403; given a revision whose content digest equals another story's, then it is refused naming that story; given --why missing, then the CLI refuses.
6. Given enforce and a submission (story.new or story.revise) failing the start gates, when it is applied, then the story stays in the inbox, unplaced, shown as returned with the findings, each finding naming the revision's content digest and the criterion's ordinal (no criterion ID), and the submission counts one round of the start station's rounds.
7. Given enforce and the start station's rounds spent by failing submissions, when the last fails, then the story is held in the inbox, story.revise is refused while held, and `satelle resume ID` by a person with role operator or owner clears the hold and grants one more set of rounds.
8. Given observe and a failing submission, when it is applied, then the failure is recorded as would_refuse (and a spent round as would_hold), and the story is placed and frozen with the findings on the item.
9. Given a story file carrying an id the ledger has, when `satelle story new FILE` runs, then the refusal names the story and, while it is in the inbox, says to use `satelle story revise FILE` (improve-09 AC 3, amended).
10. Given a story of a kind no applied workflow takes, when it is raised, then it waits in the inbox (today's unplaced), and the policy apply that first gives its kind a workflow runs its start gates and places it if they pass.
11. Given `satelle status`, `satelle tui` and `satelle story list`, when inbox stories exist, then status counts the inbox (returned, parked, held), the tui shows it in the schedule, and story list --state inbox lists each with its revision and state.
12. Given a placed story, when a plan, a finding or a verdict cites a criterion, then it cites an ID minted at placement whose digest no later event changes (a test revises an inbox story three times, places it and checks that every citation resolves to the placed text).
13. Given the change, when `satelle help stories` is read, then it describes the inbox, revise, park at submission and the freeze at placement, with no "STATUS IN THIS BUILD" caveat about it.
14. Given the implementation in satelle-2, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

improve-09 (sto_a87bea94, ids minted only by Satelle). No host story: it works on a single host and a local hub.

## Out of scope

Revising from the web and MCP (09). Binding a placed story to a host (04). Other kinds than story.
