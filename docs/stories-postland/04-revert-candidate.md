# 04 A revert candidate undoes a failed landing before anything else lands, and its stories return to code

## Description

As an owner, I want a failed deploy routed to revert to open a candidate that reverts the landing, lands before any
other candidate, is tested, approved and deployed like any other, and then returns the reverted stories to code with
the failure as findings, so that main goes back to its earlier state through the train, nothing lands on the failed
revision first, and no story is done.

SPEC 26.3 (route revert) and 26.5 (the revert candidate and unproven).

## Acceptance criteria

1. Given a train recovery station with route = "revert", when a candidate arrives, then a revert candidate is opened on the same workflow carrying no story, whose one commit reverts the candidate's landed range on current main.
2. Given a fresh candidate of the member open and not landed when the revert candidate opens, when the driver sweeps, then the fresh candidate stops where it stands (driver.wait cause revert, naming the revert candidate, no round), and once the revert candidate has landed it rebuilds at its merge station on the new main and is tested again.
3. Given a candidate at a revert recovery, when any candidate of the member other than its revert candidate reaches its land station, then it waits, whatever unproven allows; the revert candidate lands in the reverted candidate's unproven place, the two counting as one.
4. Given that revert candidate, when it runs, then it is integration-tested, approved by a reviewer of another family than the stories' authors and landed through the land command like any candidate.
5. Given the revert candidate has passed its own last post-land station, when recorded, then the reverted candidate reaches its next and each of its stories moves from landed to the landed station's return station with the post-land output as findings, approval revoked and no round counted, and the bar on landings is lifted.
6. Given a revert candidate whose own post-land station fails past its rounds, when it fails, then it is held as a fault with cause post-land, keeping its unproven place and the bar on landings.
7. Given route = "revert" on a story workflow, or a revert recovery station without a policy of mode decision, when satelle validate runs, then each is an error; given a train revert recovery station with one, then no error.
8. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

02, 03.

## Out of scope

The decision a failed revert raises (05): until it is built, a revert candidate failing past its rounds is held as in 6, which is the outcome of that decision's hold option. Environments and their handover to the revert (06). Choosing a culprit among the reverted stories (SPEC 26.8 question 1).
