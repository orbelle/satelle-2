# 05 A decide recovery asks a person whether to retry, follow up or revert

## Description

As an owner, I want a failed deploy routed to decide to ask a person, with the output as evidence, whether to retry,
raise a follow-up or revert, so that a failure whose cause needs judgement waits for a person and nothing is
silently done.

SPEC 26.3 (route decide) and 26.5 (a decide recovery keeps its unproven place).

## Acceptance criteria

1. Given deploy-failed = { action = "recover", route = "decide", policy = "post-land-failure", rounds = 2, next = "done" } on a train, when the candidate arrives, then one decision request is raised under that policy, linked to the candidate, unscreened, with the output as evidence and the options retry, follow-up and revert, each with its consequence.
2. Given that request answered retry by a person with the policy's role, when the answer is recorded, then the candidate returns to the failed station with its rounds reset and the driver runs the command again at a later sweep.
3. Given that request answered follow-up, when recorded, then the candidate takes the follow-up route (03); given it answered revert, then the candidate takes the revert route (04).
4. Given a candidate at a decide recovery, when unproven is counted (02), then it counts, so no candidate lands over it while the decision is open.
5. Given a candidate that reaches its decide recovery station once more than that station's rounds (retry answered each time and the command failing again), when it arrives the last time, then the candidate is held as a fault with cause post-land and its signature counts toward a correction (SPEC 12.4).
6. Given a revert candidate whose own post-land station fails past its rounds, when it fails, then it moves to that station's recovery station and a decision is raised under the policy the revert recovery station names, whatever that station's route, with the options retry and hold; hold holds it as in 04 AC 6.
7. Given route decide without a policy of mode decision, when satelle validate runs, then it is an error naming the station; given one with it, then no error.
8. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

02, 03, 04.

## Out of scope

Decide on a story workflow that lands its own change (10); a decide recovery reached by an expired request (09).
