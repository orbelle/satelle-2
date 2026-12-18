# 03 A failed post-land station moves its candidate to recovery, a follow-up story fixes it, and a later finish proves it

## Description

As an owner, I want a post-land command that fails past its rounds to move its candidate to the recovery station the
workflow names, with the command's output as evidence, and a follow-up route to raise one story to fix it, so that a
failed deploy has somewhere to go, the fix lands through the train, and the earlier stories are done only once a
later candidate containing them has passed every post-land station.

SPEC 26.3 (rounds, recovery, route follow-up), 26.5 (a follow-up recovery takes no unproven place) and 26.6.

## Acceptance criteria

1. Given a run station with rounds = 2 and recover = "deploy-failed", when its command fails twice, then postland.failed is recorded with the station, the landed revision, the command, its exit and the output blob, the candidate moves to deploy-failed, it is not held, main is unchanged and its stories stay at landed.
2. Given settle = "upgrade" on the failed station, when driver.rolled-back is recorded for its digest, then the candidate moves to its recovery station as in 1, not to a hold.
3. Given deploy-failed = { action = "recover", route = "follow-up", next = "done" }, when a candidate arrives, then one story with origin post-land is raised through the inbox on the station's workflow, else the member's default_workflow, its text citing the candidate, the station, the landed revision and the output's digest; it records the candidate's stories as follow_up_of and waits unconfirmed like any other story, so no driver claims it until satelle story confirm.
4. Given a follow-up open for a member and station, when another candidate of the member fails the same station past its rounds, then postland.linked links it to the open follow-up and no second story is raised.
5. Given a candidate waiting at a follow-up recovery, when unproven is counted (02), then it does not count, so a later candidate lands.
6. Given a candidate waiting at a follow-up recovery on a train whose post-land stations are two run stations, deploy then smoke, then done, when a later candidate of the same member whose landed revision contains the earlier one's passes deploy, then the earlier candidate stays waiting; when that later candidate passes smoke and reaches its terminal, then in the same transaction the earlier candidate reaches its next, its stories move from landed to done each naming proved_by, and postland.proved is recorded on the later candidate with the ancestry result.
7. Given a later candidate that reaches its terminal through every post-land station but whose landed revision does not contain the earlier one's, or one that reaches a recovery station, when recorded, then the earlier candidate stays waiting.
8. Given a post-land station without recover, a recovery station without route, or a recovery station whose next is not the terminal, when satelle validate runs, then each is an error naming the station; given route decide or revert, then an error that the route is not built in this build.
9. Given the release-train pack, when its policy is validated, then its publish station names a follow-up recovery station and validate reports no error.
10. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

01, 02.

## Out of scope

The revert and decide routes (04, 05); environments (06); a follow-up that never lands is shown by flow, not moved by a timer.
