# 03 The forge's state for a revision, read through one interface

## Description

As a factory owner whose repositories are protected by their forge, I want Satelle to read a pull request's head,
checks by name, votes, policy evaluation, mergeability, protection and bypass through one interface with a GitHub and
an Azure DevOps implementation, so that a gate can decide on the forge's state the same way for either forge.

SPEC 25.3 (the interface, the reads and the unreachable table).

## Acceptance criteria

1. Given fake GitHub and Azure DevOps servers replaying the spike's recorded responses, when State is read for a pull request and a revision, then both implementations return the same State fields (head, draft, status, checks with required and result, votes with voter as text and required, policies with blocking and result, mergeability, protected, CanBypass).
2. Given a check named satelle/... on the head, when State is read, then it is absent from Checks.
3. Given a vote whose voter carries an email address (Azure DevOps uniqueName), when State is read, then no email address is in the result.
4. Given each row of SPEC 25.3's unreachable table for each forge, when State is read, then it returns forge.Unavailable with that row's cause and, for a rate limit, the forge's retry time; given any one of the reads failing, then State returns Unavailable, never a partial State.
5. Given satelle-server's imports, when integration/satelle_server_contract_test.go runs, then no forge package is imported by satelle-server.
6. Given the implementation in satelle-2, when go test -race -count=1 ./... and go vet ./... run, then both pass.

## Depends on

02.

## Out of scope

Opening, voting and completing (05, 07, 08). The gate's result (06).
