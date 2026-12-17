# 02 A failed post-land station moves the candidate to its recovery station, and decide asks a person

## Description

As an owner, I want a post-land command that fails past its rounds to move its candidate to the recovery station the
workflow names, with the command's output as evidence, and a decide route to ask a person what to do, so that a
failed deploy has somewhere to go and nothing is silently done.

SPEC 25.3 (rounds, recovery, route decide) and 25.6.

## Acceptance criteria

1. Given a run station with rounds = 2 and recover = "deploy-failed", when its command fails twice, then postland.failed is recorded with the station, the landed revision, the command, its exit and the output blob, the candidate moves to deploy-failed, it is not held, main is unchanged and its stories stay at landed.
2. Given deploy-failed = { action = "recover", route = "decide", policy = "post-land-failure", rounds = 2, next = "done" }, when the candidate arrives, then one decision request is raised under that policy, linked to the candidate, unscreened, with the output as evidence and the options retry, follow-up and revert, each with its consequence.
3. Given that request answered retry by a person with the policy's role, when the answer is recorded, then the candidate returns to the failed station with its rounds reset and the driver runs the command again at a later sweep.
4. Given a candidate that reaches its decide recovery station once more than that station's rounds (retry answered each time and the command failing again), when it arrives the last time, then the candidate is held as a fault with cause post-land and its signature counts toward a correction (SPEC 12.4).
5. Given settle = "upgrade" on the failed station, when driver.rolled-back is recorded for its digest, then the candidate moves to its recovery station as in 1, not to a hold.
6. Given a post-land station without recover, or a recovery station without route, or route decide without a policy of mode decision, when satelle validate runs, then each is an error naming the station.
7. Given the release-train pack, when its policy is validated, then its publish station names a recovery station and validate reports no error.
8. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

01.

## Out of scope

The follow-up and revert answers' effects (03, 04): until they are built, validate refuses those routes and a decide
request offers retry only, saying so.
