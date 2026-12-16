# 06 Each host releases the stories it drove, one candidate per member main across hosts

## Description

As a factory owner with several hosts, I want each host to build release candidates only from the approved stories
bound to it, to run their integration tests, land and post-land commands itself, and to take turns at the hub's train
lock, so that a story's release runs on the machine that drove it while one candidate per member main still holds.

SPEC 22.6 decision 2b and 2d; section 14.

## Acceptance criteria

1. Given approved stories bound to hosts A and B for one member, when A's train selects, then the candidate holds only A's stories and is bound to A, and A runs merge, integration tests, land and any post-land station for it.
2. "train lock": given host A holding the member's train lock, when host B asks for it, then the hub records B waiting; when A releases it, then the lock goes to B before A can take it again, even if A has more approved stories; and given three hosts waiting, then the lock goes to them in the order they began to wait.
3. Given a story extracted from A's candidate (a failing singleton), when it returns to code, then it stays bound to A and A's replacement candidate is built by A from what remains.
4. Given a candidate bound to A, when host B sends a train step for it, then the hub refuses it with 409 "bound to host A".
5. Given a post-land install station (SPEC 22.1 decision 5) on A's candidate, when it runs, then it runs on A, and other hosts follow the build by docs/stories-self-hosting/16.
6. Given each train step, when recorded, then it carries the host stamp of 05.
7. Given a single host, when it runs, then candidates are built as today.
8. Given the implementation in satelle-2, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass, with a two-host fixture test for AC 2 and 3.

## Depends on

05 (the bound host drives), docs/stories-self-hosting/13 (post-land install settles).

## Out of scope

A train per member with several locks; batching stories of different hosts into one candidate (open question 8).
