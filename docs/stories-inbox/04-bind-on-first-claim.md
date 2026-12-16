# 04 The first host to claim a story is bound to it, with fair shares

## Description

As a factory owner with several hosts, I want the first host to claim a placed story to be bound to it, and hosts
to share new stories fairly without the hub assigning them, so that each story has one host from its first station
and no host or story starves.

SPEC 22.6 decision 2 (and 2d) and decision 9.

## Acceptance criteria

1. Given a placed, unbound story at an agent station, when an available host claims it, then the claim records host = that host's ID on the story in the same transaction, and `satelle show ID` names the host.
2. Given a placed, unbound story whose first station after the fields-only start gates is a driver station, when an available host takes it with item.take, then the story is bound to that host and that host runs the station.
3. Given a story bound to host A, when host B claims it or sends item.take, then the hub refuses with 409 "bound to host A" and records nothing.
4. Given two hosts woken by one placement, when both claim at once, then exactly one claim succeeds and the other host's sweep records the story as bound elsewhere; no second session starts (two-process test against a fixture hub).
5. Given a host with bound stories in flight, when it sees a placement, then it delays its claim by 2 s times its bound stories in flight divided by its performer slots, plus 1 s if it bound the previous story, and claims nothing when it has no free performer slot; a host with no bound story in flight claims at once.
6. Given unbound stories the host can do, when it claims, then it takes the oldest placement first.
7. "fair share": given two available hosts with equal slots and ten stories placed one at a time, when both run, then each binds five stories plus or minus one; and given one host twice as fast as the other, when both run, then the slower host still binds at least a third of them.
8. Given a story only one host can do (the only host with its member), when the other host is idle, then the idle host does not claim it and the capable host binds it when it has a free slot.
9. Given a single host, when it runs, then every story is bound to it and behaviour is otherwise unchanged.
10. Given the implementation in satelle-2, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

02 (available, capable hosts), 03 (placement), docs/stories-self-hosting/10 (a joined serve dispatches stories).

## Out of scope

Running gates and the release on the bound host (05, 06). Taking over a gone host's stories (07).
