# 08 A forge-pr story lands by completing its pull request, never by a push

## Description

As a factory owner whose repositories are protected by their forge, I want the land station to complete the story's
pull request with the forge's merge once its policies pass, record the forge's merge commit as the landed revision,
never push to a protected branch or ask for a bypass, and hold the item with the forge's reason when the forge
refuses, so that the forge's policies are the last word on what reaches main.

SPEC 25.5 and 25.6.

## Acceptance criteria

1. Given a forge-pr candidate of one story whose land station's forge gate passed on the approved revision and whose base is still main, when land runs, then the driver completes the pull request with a merge commit titled "Merge <id>: <title>" bound to the approved revision (GitHub sha, Azure DevOps lastMergeSourceCommit) and runs no land command.
2. Given the completion succeeded, when main is fetched, then the landing is recorded with landed = the forge's merge commit M and tested = the candidate revision only when M's first parent is the base, its second parent the approved revision and its tree the candidate's tree; the story is done at M and post-land stations get M as {sha}.
3. Given M's tree differs from the candidate's, when main is fetched, then the landing stands, the story is done at M, and the candidate holds post-land with cause landed-untested and one andon request.
4. Given the forge refuses the completion (each refusal of SPEC 25.6 per forge), when land runs, then the train step failed is recorded with cause land-refused and the forge's status, code and message, the candidate and its story hold at the land station, and nothing retries, switches identity or pushes.
5. Given a timeout after the completion was sent, when the driver next reads the pull request, then a merged one is recorded as landed and an open one is completed again; never twice merged.
6. Given a pending forge gate at the land station past land_wait, when it expires, then the story is extracted with the pending list as its finding, no round counted, and the candidate is rebuilt without it.
7. Given any push for a forge-pr member whose destination is main or a branch the forge reports protected, when the kernel would push, then it is refused before Git runs; and given every request the fake forges receive across this story's tests, then none asks for a bypass or auto-complete.
8. Given the implementation in satelle-2, when go test -race -count=1 ./... and go vet ./... run, then both pass.

## Depends on

06, 07.

## Out of scope

Several stories per candidate (SPEC 25.10 question 1). Promotion between environments.
