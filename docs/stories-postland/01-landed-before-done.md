# 01 A landed story is done only when its candidate's last post-land station passes

## Description

As an owner whose stories are only finished when a deploy proves them, I want a landed story to wait at landed until
its candidate's post-land stations have passed, so that a story is never recorded done before its proof.

SPEC 25.2 and 25.6.

## Acceptance criteria

1. Given a delivery workflow whose approved station's next is landed = { wait = "landed", return = "code", next = "done" } and a train whose land station is followed by a run station, when the candidate lands, then each selected story moves from approved to landed, not to done, and no improvement.due is recorded for it.
2. Given that candidate, when its last post-land station's command exits 0, then in the same transaction the candidate reaches its terminal and each story moves from landed to done, the advance naming the candidate, the station, the landed revision and the evidence of every post-land station, and improvement.due is recorded.
3. Given a train with no post-land station selecting from a workflow with a landed station, when the candidate lands, then each story moves through landed to done in the landing transaction.
4. Given a post-land command that fails, when it fails within its rounds, then the stories stay at landed and satelle status and satelle show list each as "landed at REV, not proven: CANDIDATE at STATION"; when it fails past its rounds, then the candidate is held as today and its stories still stay at landed, not done.
5. Given a train with a post-land station whose selected workflow's selection station is followed by the terminal, when satelle validate runs, then it reports an error that the stories would be done before their proof; given a landed station whose return has no worktree or whose next is not terminal, then an error; given a landed station that no train with post-land stations selects, then an advisory.
6. Given a story at landed, when satelle cancel names it, then it is refused, naming the candidate.
7. Given the jidoka-delivery and release-train packs added together, when the policy is validated, then the delivery workflow declares landed after approved and validate reports no error.
8. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

None.

## Out of scope

The train lock and unproven (02). A failure past its rounds goes to a recovery station only from 03; until then it holds the candidate as today, with its stories at landed.
