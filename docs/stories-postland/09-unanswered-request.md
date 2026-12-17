# 09 An unanswered post-land request expires into recovery

## Description

As an owner, I want a post-land request that nobody answers to expire at its station's bound and route its candidate
to recovery, while the work behind it is selected and tested but does not land over it, so that an unanswered act
is visible, bounded and never ends in a silent done.

SPEC 25.4 (unanswered) and 25.5.

## Acceptance criteria

1. Given a request station with expires = "24h", when its request is open, then the candidate keeps its environment and its unproven place, and its stories stay at landed.
2. Given that request open and approved stories behind it, when the driver sweeps, then they are selected, merged and integration-tested into the next candidate, which waits at its land station (driver.wait cause unproven, naming the candidate and the request).
3. Given the expiry reached, when the driver sweeps, then request.expired is recorded, the request can no longer be answered, and the candidate moves to its recovery station with the expiry as evidence.
4. Given a decide recovery reached by expiry, when the candidate arrives, then its decision offers retry, and retry raises the request again with a new expiry.
5. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

05, 08.

## Out of scope

Reminders to the person before expiry.
