# 01 Report Satelle 1.x leftovers in satelle factory doctor

## Description

As a factory owner running Satelle 2 beside Satelle 1.x on one host, I want `satelle factory doctor` to report every
1.x leftover that can affect this factory, each with its fix and a stable name, and `satelle init` to recognise a
1.x `.satelle/`, so that a repository driven by both versions, a session left without Satelle 2 hooks or 1.x
auto-mode text that widens the never-list is seen before a story runs.

SPEC 23.4, 23.5 and 23.7 (the v1 checks); step C1 of 23.2.

## Acceptance criteria

1. Given a host with no Satelle 1.x (no 1.x units, no ~/.satelle/config.toml, satelle on PATH is Satelle 2 or absent, no 1.x lines in user-level settings), when `satelle factory doctor --json` runs, then it reports v1.units, v1.binary, v1.origin, v1.hooks, v1.substrate, v1.automode and v1.branches, each pass with detail "no Satelle 1.x found".
2. Given 1.x units satelle.service, satelle-sync.timer or satelle-follow.service enabled or active (a fake systemctl in the test), when doctor runs, then v1.units warns, naming each unit and the fix `satelle-1 service uninstall` (the 1.x binary under its current name), and never fails.
3. Given the first satelle on PATH reports a 1.x version, when doctor runs in a control checkout whose harness files are installed and whose .satelle/runtime/hook-binary is absent, then v1.binary fails with the fix `satelle install --harness claude --binary PATH`; with the pin present it warns; with satelle on PATH being Satelle 2 it passes.
4. Given ~/.satelle/config.toml listing a project path whose checkout's .satelle/repos.toml or own origin names the origin of this factory's control repository or a member (compared after removing userinfo and a trailing .git), when doctor runs, then v1.origin fails naming the 1.x project and the fix `satelle migrate-1x member ...`; a listed path that is missing or unreadable warns; nothing listed passes.
5. Given a control or member checkout tracking 1.x hook commands (`satelle hook gate|context|prompt|stopcheck --harness`, .agents/hooks.json's satelle key, .cursor/hooks.json running satelle hook, .grok/hooks/satelle.json or .pi/extensions/satelle.ts), when doctor runs, then v1.hooks fails naming each file; given 1.x .satelle/ files (repos.toml, harness.toml, init.toml, volatile.toml, queues/, auto-mode.md, session.md, doctor.toml, or a satelle.toml without name), then v1.substrate fails naming each; both name `satelle migrate-1x` as the fix.
6. Given ~/.claude/settings.json whose autoMode.environment holds 1.x lines (naming 1.x verbs such as `satelle set`, `queue fire`, `story seat`, `satelle ledger`) or ~/.gemini/antigravity-cli/settings.json permissions entries 1.x added, when doctor runs, then v1.automode warns, showing only the matched lines cut to 80 characters and never any other key (a test puts a secret-looking value under env and asserts it is absent from text and --json output); a line or allow entry that reads as permitting a never-list act (SPEC 9.6) fails.
7. Given a member whose migrate-1x record exists and whose origin has a branch matching the 1.x project's branch_prefixes (bare id by default) created after the record, when doctor runs, then v1.branches warns naming it; it never fails.
8. Given any v1 check, when doctor runs, then it writes nothing (the test of factory-01 AC 1 extended: checkouts, .satelle/, $XDG_CONFIG_HOME, ~/.satelle/ and user-level settings unchanged) and `satelle doctor` in a control or member checkout prints the same v1 lines.
9. Given a directory whose .satelle/ is 1.x's (a satelle.toml without name, or any v1.substrate file), whether satelle.toml is tracked or not, when `satelle init` runs, then it refuses, changes nothing and names `satelle migrate-1x self CHECKOUT` or `satelle migrate-1x control CHECKOUT` (SPEC 23.7), instead of calling it an existing factory on a new host.
10. Given every argv a 1.x hook file can send (`satelle hook gate|context|prompt|stopcheck --harness claude|grok|pi|cursor|agy`, with empty and garbage stdin), when the Satelle 2 binary runs it, then it exits 0 and prints no decision (a table test), because exit 2 would block a Claude Code tool call (SPEC 9.3).
11. Given `satelle help commands`, when read, then it documents the v1 checks, their warn and fail conditions and fixes.
12. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

factory-01 (sto_ca6ecd82, done); agents-01 (sto_48779534, done).

## Out of scope

Fixing anything (doctor is read-only). Registering v1.origin and v1.hooks as required host checks at the hub
(docs/stories-inbox/02 carries SPEC 22.6 decision 3's list, amended by 23.5). macOS and Windows units.
