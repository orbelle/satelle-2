# 04 A revert candidate undoes a failed landing, and its stories return to code

## Description

As an owner, I want a failed deploy routed to revert to open a candidate that reverts the landing, is tested,
approved and deployed like any other, and then returns the reverted stories to code with the failure as findings, so
that main and the environment go back to their earlier state through the train and no story is done.

SPEC 25.3 (route revert) and 25.5 (the revert candidate takes the lock and environments first).

## Acceptance criteria

1. Given a train recovery station with route = "revert", when a candidate arrives, then a revert candidate is opened on the same workflow carrying no story, whose one commit reverts the candidate's landed range on current main, and it takes the train lock before any fresh candidate.
2. Given that revert candidate, when it runs, then it is integration-tested, approved by a reviewer of another family than the stories' authors and landed through the land command like any candidate.
3. Given the revert candidate has passed its own post-land stations, when its last passes, then the reverted candidate reaches its next and each of its stories moves from landed to the landed station's return station with the post-land output as findings, approval revoked and no round counted.
4. Given a revert candidate whose own post-land station fails past its rounds, when it fails, then it moves to that station's recovery station and takes the decide route there under the policy the revert recovery station names, whatever that station's route; given a revert recovery station without a policy of mode decision, when satelle validate runs, then it is an error.
5. Given route = "revert" on a story workflow, when satelle validate runs, then it is an error.
6. Given a decide request answered revert, when recorded, then the candidate takes the revert route as in 1.
7. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

02.

## Out of scope

Choosing a culprit among the reverted stories (SPEC 25.8 question 1).
