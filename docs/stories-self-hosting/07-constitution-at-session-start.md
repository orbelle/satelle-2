# 07 Hooks give interactive sessions the constitution

**As** a person opening a harness in the control checkout, a member checkout or a story worktree,
**I want** the session given the constitution at start and after compaction,
**so that** an agent I steer by hand knows the repository as a driven one does.

SPEC 22.2 decision 4.

## Acceptance criteria

1. Given an applied policy with a factory constitution, when a Claude Code session starts in the control checkout, then the SessionStart additionalContext holds Satelle's lines followed by the factory constitution.
2. Given a session starting in a member checkout or a story worktree of member satelle-2, then it holds the factory's then satelle-2's constitution, read from the control checkout at the applied revision.
3. Given a compaction (SessionStart with source compact), then the constitution is given again; a UserPromptSubmit after a delivered SessionStart does not repeat it.
4. Given a control checkout that cannot be read, or git show failing, within the hook's budget, then the context says in one line that the constitution could not be read, the hook gives no decision, and the gap is recorded (SPEC 9.3).
5. Given `satelle context` in a leased worktree, then it prints the composed constitution as the driven prompt does.
6. Given grok, pi and cursor hooks where their protocol carries session-start context, then the same text is given; where it does not, doctor says so.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`hook/claude.go` (context), `hook/lease.go` (member and control resolution), `cmd/satelle/work.go` (satelle context), `hook/doctor.go`, `help/topics/hooks.md`.

## Out of scope

Budgets beyond the 8 KB error and 4 KB advisory (05).
