# 02 Prove that Satelle 2 sessions run only Satelle 2 hooks on a host with 1.x installed

## Description

As a factory owner about to start a second factory beside Satelle 1.x, I want a test and a recorded run showing
that a driven and an interactive Satelle 2 session on a host with 1.x installed run only Satelle 2 hooks, under the
auto-mode text their factory intends, so that 1.x hook files, the 1.x binary on PATH, 1.x user-level settings and
1.x units are known not to act in Satelle 2's sessions before any repository moves.

SPEC 23.4 (the proof); step C2 of 23.2. Code (the test) and a process item in satelle-2-factory (the owner's run).

## Acceptance criteria

1. Given a fixture host in one integration test (its own HOME and XDG directories) with a fake 1.x binary named satelle first on PATH that exits nonzero on hook-v2 and appends every invocation to a log, a fixture ~/.satelle/config.toml registering a 1.x control repository with 1.x hook files, a user-level settings file with 1.x autoMode lines, and a v2 factory beside it, when a driven session (the fixture harness under the driver) runs a PreToolUse and a SessionStart hook, then the fake 1.x binary's log is empty, the v2 hook events are recorded at the factory's hub, and hook-gaps.log is empty.
2. Given that host, when an interactive session's hooks run as Claude Code runs them (the shim, with SATELLE_BIN unset), then without .satelle/runtime/hook-binary the shim records a gap and prints no decision, and the fake 1.x binary ran only the hook-v2 probe and recorded nothing else; with the pin, the v2 hook events are recorded and no gap is written.
3. Given that host, when `satelle factory doctor --json` runs, then v1.binary fails unpinned and passes or warns pinned, v1.automode warns, and v1.origin fails once the fixture 1.x project's repos.toml lists a member of the v2 factory and passes when it does not.
4. Given the driver's launch of the driven session, when the test reads the --settings file it passed, then its digest equals the one `satelle policy apply` generated for the applied revision, and its hard_deny carries the never-list (SPEC 9.6).
5. Given the owner's run on the workstation with 1.x 1.0.332 and its units installed (the process item), when one story of the second factory (or of satelle-2-factory before 04) is driven to done by its user service and the owner opens one interactive Claude Code session in the control checkout, then the item's evidence holds: both sessions' session.seen events at the v2 hub naming the v2 build; hook-gaps.log empty; the size and modification time of every ~/.satelle/<RepoKey>/ledger/ file unchanged across the run; the --settings digest of criterion 4; and `satelle factory doctor --json` before and after, with no v1.automode line failing.
6. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass (the fixture-host test runs in the normal suite).

## Depends on

01; service-01 (sto_660b918e) for the run through the user service; harness-05 (sto_f73d337c) only if it has landed
before the run.

## Out of scope

Removing 1.x's user-level lines (the owner, by hand, SPEC 23.6). Hosts other than the workstation. Grok, pi and
Cursor sessions (no Satelle 2 wiring for them yet, stage 15).
