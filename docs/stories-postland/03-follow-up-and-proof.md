# 03 A follow-up story fixes a failed post-land station, and a later landing proves the earlier one

## Description

As an owner, I want a failed deploy routed to follow-up to raise one story to fix it and to be proved by the next
landing that passes the same station, so that the fix lands through the train and the earlier stories are done only
once a deploy containing them has passed.

SPEC 25.3 (route follow-up) and 25.5 (a follow-up recovery holds no environment and no unproven place).

## Acceptance criteria

1. Given a recovery station with route = "follow-up", when a candidate arrives, then one story with origin post-land is raised through the inbox on the station's workflow, else the member's default_workflow, its text citing the candidate, the station, the landed revision and the output's digest.
2. Given a follow-up open for a member and station, when another candidate of the member fails the same station past its rounds, then postland.linked links it to the open follow-up and no second story is raised.
3. Given a candidate waiting at a follow-up recovery, when a later candidate of the same member passes the same station and its landed revision contains the earlier one's, then in the same transaction the earlier candidate reaches its next, its stories move from landed to done each naming proved_by, and postland.proved is recorded on the later candidate with the ancestry result.
4. Given a later candidate passing the same station whose landed revision does not contain the earlier one's, when it passes, then the earlier candidate stays waiting.
5. Given a decide request answered follow-up, when recorded, then the candidate takes the follow-up route as in 1.
6. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

02.

## Out of scope

Environments (06); a follow-up that never lands is shown by flow, not moved by a timer.
