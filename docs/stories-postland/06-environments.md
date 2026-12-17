# 06 One candidate in an environment at a time, in landing order

## Description

As an owner, I want a post-land station to name an environment and the hub to let one candidate of a member into it
at a time, in landing order, so that one environment never receives two candidates at once and an older landing
never deploys over a newer one.

SPEC 25.5 (environments).

## Acceptance criteria

1. Given a post-land station naming environment = "fly-satelle-dev", when a candidate reaches it, then environment.entered is recorded on the candidate and the hub holds that member's environment lock for it until it leaves the last station on its path naming the environment, when environment.left is recorded.
2. Given that lock held by one candidate, when another candidate of the member reaches a station naming the environment, then it waits (driver.wait cause environment, naming the holder) with no round counted, and enters when the lock is released.
3. Given two candidates waiting for an environment, when it is released, then the one that landed first enters first; given a revert candidate waiting, then it enters before any other.
4. Given a candidate holding an environment moved to a decide recovery or held, when the driver sweeps, then it keeps the environment; given one moved to a follow-up or revert recovery, then environment.left is recorded and the next enters.
5. Given a post-land station with no environment, when a candidate reaches it, then no lock is taken.
6. Given two hosts driving candidates of one member, when both reach the environment, then the hub grants the lock to one (SPEC 22.6).
7. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

05.

## Out of scope

Promotion between environments and schedules.
