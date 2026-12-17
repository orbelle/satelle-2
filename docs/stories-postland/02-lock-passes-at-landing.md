# 02 The train lock passes at the landing, and unproven bounds the landed candidates still unfinished

## Description

As an owner, I want the next candidate to be selected, merged and tested while a landed one runs its post-land
stations, but to land only while fewer than unproven landed candidates are unfinished, so that a long deploy does not
stop the train and landed, unproven work stays bounded.

SPEC 26.5 (the train lock, unproven).

## Acceptance criteria

1. Given a candidate that has landed and stands at a post-land station, when the driver sweeps, then a new candidate of the same member is opened, selected, merged on the new main and integration-tested.
2. Given unproven unset on the land station and one landed candidate unfinished at a post-land station, when the next candidate reaches its land station, then it waits (driver.wait cause unproven, naming the unfinished candidate) with no round counted, keeping its test evidence and approval while main is unchanged, and lands once the earlier candidate reaches its terminal.
3. Given unproven = 2, when one landed candidate is unfinished, then the next candidate lands.
4. Given a landed candidate held as a fault at a post-land station, when the driver sweeps, then it still counts toward unproven, so no candidate lands over it until a person resolves it.
5. Given a candidate that has not landed, when unproven is counted, then it does not count, and the lock still allows one unlanded candidate per member and train workflow.
6. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

01.

## Out of scope

Recovery stations and which of them count (03, 04, 05); request stations (07); environments (06).
