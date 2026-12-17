# 08 A verify command checks a person's act before the candidate moves on

## Description

As an owner, I want the station's verify command to run after a person answers done, and the candidate to move on
only when it passes, so that the act's effect is proved and the person's word is only the receipt.

SPEC 25.4 (the verify).

## Acceptance criteria

1. Given a request answered done with a receipt, when the driver sweeps, then it runs the station's verify command as a post-land command with SATELLE_REQUEST, SATELLE_RECEIPT and SATELLE_ANSWERED_BY in its environment and {sha} filled.
2. Given verify exits 0, when recorded, then postland.verified names the request, the receipt and the output blob, and the candidate moves to its next.
3. Given verify fails within the station's rounds, when recorded, then a round is counted and a new request is raised citing the verify output, and the candidate waits for its answer.
4. Given verify fails past the station's rounds, when recorded, then the candidate moves to its recovery station with the verify output as evidence (03).
5. Given verify cannot launch, when it runs, then it is a wait (SPEC 12.2) and counts no round.
6. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

03, 07.

## Out of scope

Expiry (09); until it lands, validate still reports a complete request station as not built (07).
