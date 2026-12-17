# 05 One pull request per story, opened at its first present and updated on rework

## Description

As a factory owner whose repositories are protected by their forge, I want the driver to open a draft pull request
for a forge-pr story at its first present, publish it before any vote, and keep updating that same pull request on
rework, so that the forge has one record of the story from its first presentation to its landing.

SPEC 25.2.

## Acceptance criteria

1. Given a forge-pr story's first presentation whose revision is story/<id>'s head on origin, when the driver records it, then it opens a draft pull request story/<id> into main as the land identity and records pr.opened (provider, repository, number or id, URL, base, head) once.
2. Given the story enters a station carrying an approval, judge or forge gate, when it enters, then the pull request is published (pr.published) before any vote; given a return to code, then it is turned back into a draft (pr.drafted).
3. Given a second presentation, when it is recorded, then no pull request is opened and the recorded one's head is the new revision; given a second pr.opened for the item, then the ledger refuses it.
4. Given an open call whose outcome is unknown, or an open pull request for story/<id> opened by hand, when the driver would open one, then it adopts the existing one and records pr.opened for it.
5. Given the title and description, when composed, then the title is "<id>: <title>" trimmed to 200 characters, and the description holds the trailer lines, the risk section (effective risk with its parts, member, category, tags, size, gates passed and failed), the criteria and the history, in that order, at most 4,000 characters, built from ledger facts only.
6. Given the pull request closed or abandoned on the forge while the story is open, when the driver next reads it, then the story holds (forge-closed); given the story cancelled, then the driver closes or abandons the pull request with a comment naming the superseding story.
7. Given the implementation in satelle-2, when go test -race -count=1 ./... and go vet ./... run, then both pass.

## Depends on

03, 04.

## Out of scope

Reading policy state for a gate (06). Votes (07).
