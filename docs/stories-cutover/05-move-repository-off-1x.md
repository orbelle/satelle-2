# 05 Move one company repository off 1.x into the second factory

## Description

As a factory owner, I want each company repository moved from its 1.x factory into id4me-operations-2-factory as one
recorded, reversible step, one repository at a time, so that a repository is never driven by both versions and a
failed move returns it to 1.x.

SPEC 23.5 and 23.7; step C5 of 23.2. A process item raised once per repository (id4me.planning first, then
id4me.labs, id4me.dashboard and id4me.agentbox, lowest risk first), in id4me-operations-2-factory.

## Acceptance criteria

1. Given the repository's 1.x work, when the move starts, then no item of it is in flight in 1.x and no seat is held (finished, parked or cancelled in 1.x first; seats released with 1.x `story release ID --session` on their machine).
2. Given `satelle migrate-1x member CHECKOUT --from id4me-operations-factory --into id4me-operations-2-factory --dry-run`, when it runs, then its output is the item's first evidence and lists no refusal.
3. Given the run without --dry-run and the owner's pushes, when the printed process story is submitted and applied, then the member is declared in the second factory's policy, and its record path is in the evidence.
4. Given the factory host, when `satelle factory doctor --json` runs, then v1.origin, v1.hooks and v1.substrate pass for the member.
5. Given a first story on the member, when it is driven, then it lands by a fast-forward of the tested revision on a story/<id> branch and reaches done.
6. Given a failure before criterion 5 holds, when the owner rolls back, then `satelle migrate-1x restore RECORD` and a process item removing the member return the repository to 1.x, and the item records the rollback and its cause.
7. Given the repository's 1.x backlog, when the move is done, then it stays in 1.x, listed in the record, for the final import (10).
8. Given the satelle-2 build used, when `go test -race -count=1 ./...` and `go vet ./...` run on its revision, then both pass.

## Depends on

03, 04 (the readiness bar recorded).

## Out of scope

Importing history (10). Retiring the 1.x control repository (`satelle migrate-1x control`, after the last of its
targets has moved; recorded on the last repository's item).
