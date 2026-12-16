# 06 Every driven prompt carries the composed constitution

**As** the factory owner,
**I want** performers, judges, reviewer-approvers and the screener all given the factory's and the member's constitution,
**so that** a reviewer judges against the same understanding of the repository the author worked under, and the evidence shows it.

SPEC 22.2 decision 4.

## Acceptance criteria

1. Given a story of member satelle-2 at a performer station, when the driver builds the prompt, then it holds the factory's constitution then satelle-2's, before principles and skill, and the recorded prompt blob contains both.
2. Given a judge or approval station on that story, when the cold reviewer prompt is built, then it holds the same composed constitution, and the verdict's recorded prompt digest covers it.
3. Given the composition, then one exported function builds it for every prompt (performer, judge, approver), so the screener's prompt builder, which does not exist yet (factory/andon.go forwards every request unscreened, SPEC 15.2), uses it when it is built.
4. Given a member with no constitution of its own, then the prompt holds the factory's only, with no empty heading; given no constitution at all, then no constitution section appears.
5. Given a constitution changed on a process item's branch but not applied, then no prompt carries the change.
6. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`driver/prompt.go`, `judge/run.go` and `judge/panel.go` (review prompt), `integration/driver_test.go`.

## Out of scope

Interactive sessions (07); the screener's prompt, which comes with the screener.
