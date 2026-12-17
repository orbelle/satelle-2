# 10 Post-land stations after a story workflow's own landing act on the story

## Description

As an owner of a process change that lands and applies itself, I want run and request stations after a story
workflow's land or apply station to act on the story itself, so that the story is done only when its own proof
passes.

SPEC 25.2 (where they stand) and 25.3.

## Acceptance criteria

1. Given a story workflow land, then apply, then a run station, then done, when satelle validate runs, then it reports no error; given a run or request station before the land or apply station, then an error.
2. Given a story at that run station, when its command exits 0, then the story reaches done; when it fails past its rounds, then the story moves to its recovery station with the output, its landed revision unchanged.
3. Given a request station on that workflow, when the story reaches it, then the request, answer, verify and expiry behave as for a candidate (07, 08, 09), linked to the story.
4. Given a follow-up recovery on a story workflow, when a later story of the same member reaches its terminal through every post-land station on a revision containing this one's, then this story reaches its recovery station's next, the terminal, naming proved_by; when the later story passes only the failed station, then this story stays waiting.
5. Given a decide recovery on a story workflow, when the story arrives, then its decision offers retry and follow-up, not revert.
6. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

03, 05, 07, 08, 09.

## Out of scope

The driver performing land and apply for a story workflow (SPEC 13, M.1).
