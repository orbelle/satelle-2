# 08 Check runs for gate results and status on the source issue

## Description

As a person following work on GitHub, I want each gate result on a story's presented revision shown as a check run,
and the source issue to carry one status comment that follows the story from submission to done or cancellation, so
that I see the factory's verdicts where the code lives, while the ledger stays the only evidence and nothing on
GitHub can move a story.

SPEC 24.8 and 24.12.

## Acceptance criteria

1. Given a gate result recorded for a presentation of a story on a linked member, when its outbox row is processed, then one check run is created completed on the presented revision's commit, named satelle/<station>/<gate>, with conclusion success for pass, failure for fail and neutral for observe's would_refuse or an infrastructure wait, a summary of the verdict's recorded one-line reason, and the workspace item page as details URL.
2. Given a story with a GitHub source and status posting on, when it is submitted, then one comment is created on the source issue naming the story id, its state (in the inbox, parked) and the item link, and its id is kept on the row; given placement, approval, done (with the landed commit) and cancellation (with its superseding story), then that comment is edited to say so.
3. Given any post, when composed, then it carries only ledger facts (ids, states, station and gate names, recorded reasons, commits, links) and never the issue's text or any session output; a test raises a story whose issue body holds marker text and finds it in no post.
4. Given each post, when made, then its installation token is for the one linked repository and the one permission (checks: write or issues: write) and revoked after; given a row for a repository not linked to the workspace whose event it reports, then it is refused before a token is minted.
5. Given a check run re-requested or edited on GitHub, or a comment edited or deleted, when that happens, then nothing is received (the App subscribes to no check_run, check_suite, status or pull_request event) and nothing in the workspace changes; no gate reads a provider and no post is read back as evidence.
6. Given a story's item page, when viewed, then it links the repository's pull requests for story/<id> by URL; the server opens, reviews, labels and merges no pull request.
7. Given the credentials test of 03 extended over every post, when run, then no marker appears anywhere it lists.
8. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

07; 03 (tokens); 05 (sources).

## Out of scope

Labels on the source issue (SPEC 24.16 question 4). Pull request reviews and commit statuses (SPEC 24.15). Posting
from a local hub (SPEC 24.13: the member's own commands).
