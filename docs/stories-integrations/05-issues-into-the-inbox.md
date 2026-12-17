# 05 A labelled GitHub issue becomes an inbox story, parked, raised once

## Description

As a factory owner whose stories start in GitHub issues, I want an issue carrying the routing label in a linked
repository to become a story in my workspace's inbox, parked until a person reads it, with its source recorded and
never raised twice, so that issues reach the factory under the inbox rules without a stranger's text reaching an
agent unread.

SPEC 24.6, 24.7 (the source key), 24.11 (routing) and 24.12.

## Acceptance criteria

1. Given a linked member M with routing label satelle, when issues opened arrives with the label, issues labeled arrives adding it, or issues reopened arrives with it and no story has its source key, then the server sends story.new as the integration principal in the transaction that marks the delivery processed; given any other action, or the label absent, then nothing is raised.
2. Given that story, when recorded, then its member is M (never from the issue's text), origin github, Source github:<repository id>#<issue number>, and the story.new event carries the source record (provider, repository id and owner/name, issue number and URL, delivery id, event, action, author and labeller as provider logins); the actor is the integration principal, actor_kind agent (one of the existing three: ledger.ValidKind, ledger.Verify and factory.CheckCommit accept it unchanged, and a test verifies the event on a replica built from the previous release's verifier), host github, session the delivery id; no binding, role or principal is created for the author or labeller.
3. Given an issue body whose headings are exactly sections the story shape declares and that passes the 17.4.6 round trip, when composed, then those sections are used; given any other body (extra headings, an unclosed fence), then the whole body is quoted line by line under the shape's first section; either way a last line links the issue, and the title is the issue's, trimmed to 200 characters.
4. Given the issue's labels, when composed, then the routing label is dropped, a label category:<name> sets the category, and the rest become tags lower-cased with characters outside a-z, 0-9, - and : replaced by -, at most 16 of at most 40 characters; labels that do not fit are listed on the source record.
5. Given default routing, when the story is recorded, then it is submitted parked: it has no station, workflow version or criteria IDs until a person unparks it, which runs its start gates on that revision; given routing placed on a private repository, then the kernel places it when its start gates pass, and in enforce a failing one is returned with findings (22.6 decision 7).
6. Given routing placed, when the owner sets it on a public repository, then integration.route is refused; given a private repository with routing placed, when a repository publicized delivery arrives for it, then the server, in-process as the integration principal, records integration.routed (reason publicized) back to parked, and the next routed issue is submitted parked; given repository privatized, then nothing changes.
7. Given a story already raised from an issue, when a second delivery for the same issue routes (another delivery id, a relabel, a reopen), or the story was cancelled and the issue is relabelled, then factory.NewStory refuses the source key, nothing is recorded and the delivery ends as duplicate naming the story; given the same delivery id twice, then 04's check inserts nothing.
8. Given the story's item page and MCP get_item, when read, then the body is rendered escaped as any story body, the source record is shown with the author and labeller as text, and no log line, check run or comment carries the issue's text.
9. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

04; docs/stories-inbox/03 (hub-03a and hub-03b: the inbox and park at submission).

## Out of scope

Later changes to the issue (06). Outbound status (07, 08). Pull request events.
