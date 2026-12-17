# 04 A member declares landing = "forge-pr", and validate holds its rules

## Description

As a factory owner, I want a member to declare that it lands through its forge's pull request, with validate
refusing every configuration that could push its main or wait on the wrong thing, so that the mode is set in reviewed
substrate and cannot be half declared.

SPEC 25.1.

## Acceptance criteria

1. Given [members.X] landing = "forge-pr" with [members.X.forge] provider and land_identity, when the policy is validated, then it passes; given landing unset, then the member is push, as today.
2. Given each refusal SPEC 25.1 lists (an unknown landing, a missing provider or land_identity, a provider that disagrees with the origin, a land command on a forge-pr member or on its train's land station, select max other than 1, no forge gate at the land station, a forge gate on a push member's workflow, a check named satelle/..., a review_identity equal to a land_identity), when validated, then each is an error with file, location, consequence and repair.
3. Given a forge-pr member with no forge gate before its train, when validated, then the advisory is reported.
4. Given agents.toml [agents.X] review_identity, when the pool is loaded, then it is kept on the entry and shown by satelle validate --plan.
5. Given the implementation in satelle-2, when go test -race -count=1 ./... and go vet ./... run, then both pass.

## Depends on

01.

## Out of scope

Any forge call.
