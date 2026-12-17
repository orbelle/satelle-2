# 06 Changes to a source issue are noted, never applied to the story

## Description

As a person working a workspace's inbox, I want an edit, relabel, close, reopen, delete or transfer of a story's source
issue recorded as a note on the story, shown in the inbox and status, and a way to revise an inbox story from the
latest source myself, so that I see what changed at the source while no outside change ever alters a story by itself
or touches a placed story's acceptance.

SPEC 24.7.

## Acceptance criteria

1. Given an inbox story raised from issue I, when issues edited arrives for I, then source.note is recorded by the integration principal with the event, action, delivery id and a blob of the new title and body, the item is marked "source changed since submission", and its content digest, fields and revision are unchanged.
2. Given an inbox story, when the routing label is removed, the issue is closed, reopened, deleted or transferred, then source.note is recorded and the item is marked "no longer routed", "source closed" (cleared by reopened) or "source gone"; given the routing label added again or other labels changed, then nothing is recorded.
3. Given a placed story, when any of those events arrives, then source.note is recorded and the story's station, state, criteria and their digests are unchanged, no request is raised and nothing stops (a test checks each event on a placed story at an agent station).
4. Given source.note for an item whose source is another integration's or none, when sent by the server, then it is refused; given any credential sending it over /v1, then it is refused (02 AC 7).
5. Given a person with role intake or operator on an inbox story marked "source changed since submission", when they open the revise form (hub-09), then it offers "fill from source" with the latest source text composed as 05 AC 3 composes it; submitting is the person's story.revise, recorded as theirs with their reason.
6. Given satelle status, story list --state inbox and the web inbox, when inbox stories carry source marks, then each is shown with its mark and status counts them.
7. Given a gate, a judge, a plan prompt or an agent session's context, when it reads an item, then no source note or its blob is included (a test builds a session's prompt for a placed story with notes and finds none).
8. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

05; docs/stories-inbox/09 (hub-09: the revise form).

## Out of scope

Changing a placed story (never). A request to the owner on a closed source (SPEC 24.16 question 3).
