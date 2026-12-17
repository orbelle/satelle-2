# 07 A post-land request asks a person for an act and records the receipt

## Description

As an owner, I want a post-land station to ask a person for an act only a person can do, such as a break-glass run
with a one-time code, and to record the answer with its receipt or a decline, so that a person's act after the merge
has a form the workflow waits for.

SPEC 25.4 (the request, the answer) and 25.6.

## Acceptance criteria

1. Given a request station (action = "request") with a policy of mode person, act, receipt, verify, expires and recover, when a candidate reaches it, then the driver raises one request linked to the candidate, unscreened, its question the act with {sha} and {candidate} filled, naming the receipt expected, the landed revision, the stories and the expiry, and the candidate waits at the station with no lease.
2. Given that request, when a person with the policy's role answers done with a receipt, then the answer is recorded with the receipt; given no receipt, then it is refused; given an agent principal, then it is refused.
3. Given that request, when a person answers decline with a reason, then the candidate moves to its recovery station with the reason as evidence (03).
4. Given a candidate at a request station, when unproven is counted (02), then it counts.
5. Given a request station without a policy of mode person, or without act, receipt, verify, expires or recover, when satelle validate runs, then each is an error naming the station.
6. Given satelle status, satelle tui and satelle show, when a request station's request is open, then each shows the request, its age and its expiry on the candidate.
7. Given the help topic on post-land stations, when read, then it says a receipt names the run and never carries the one-time code.
8. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

02, 03.

## Out of scope

The verify command after the answer (08); expiry and the environment a request station names (09). Until 09 lands,
validate also reports a complete request station as an error, not built in this build, so no factory applies one
whose act is never verified or never expires; the tests build the policy directly.
