# 03 Move a repository off Satelle 1.x with satelle migrate-1x, and back

## Description

As a factory owner moving repositories from Satelle 1.x to Satelle 2, I want one command that archives a
repository's 1.x files, installs Satelle 2's and records what it did, refuses while 1.x still has work in flight there,
and restores the repository and the host from its record, so that each repository's cut-over is one recorded,
reversible step and never a period in which both versions drive it.

SPEC 23.5 and 23.7; step C3 of 23.2.

## Acceptance criteria

1. Given `satelle migrate-1x member CHECKOUT --from V1CONTROL --into V2CONTROL`, when it runs, then it tags V1CONTROL's HEAD `satelle-1x/<repo>/<UTC stamp>`, makes one commit there removing the target's repos.toml entry and .satelle/repos/<target>/, makes one commit in CHECKOUT removing any 1.x file it carries (none when it carries none), writes V2CONTROL's members.local.toml entry as `satelle factory setup` writes it and a process story file .satelle/stories/member-<name>.md carrying the exact [members.<name>] table, pushes nothing, and prints `git push` for each commit and `satelle story new` for the story file.
2. Given `satelle migrate-1x self CHECKOUT` on a 1.x project that governs only itself, when it runs, then it tags HEAD, makes one commit removing .satelle/ and the 1.x hook entries (keeping every other key of .claude/settings.json and the other harness files), copies the machine-local 1.x files to the host archive, runs `satelle init` and `satelle install --harness NAME` for each harness whose CLI is installed, writes .satelle/runtime/hook-binary with the running binary's absolute path, and prints the 1.x `project remove CHECKOUT` command and `satelle service install`.
3. Given `satelle migrate-1x control V1CONTROL` whose repos.toml lists no target, when it runs, then it tags HEAD, makes one commit removing .satelle/ and the 1.x hook entries, copies its machine-local files, and prints the 1.x `project remove` command and the GitHub archive step; with a target still listed it refuses naming it.
4. Given the repository's 1.x project, when any mode runs, then it refuses before writing, listing what it found, when: an item of the repository is in a 1.x state other than backlog, done or cancelled, or holds a seat; the project has unsynced 1.x events; a checkout it would commit in is dirty; a 1.x branch (the project's branch_prefixes, bare id by default) has commits not on main and --leave-branches is absent; for member, V2CONTROL fails factory doctor's control or substrate checks or the name is declared; for self, CHECKOUT already holds a Satelle 2 ledger. 1.x state is read only through the 1.x binary (--v1-bin, default the satelle on PATH reporting 1.x), read-only, and the command opens no network connection of its own (a test with a fixture 1.x binary that logs its argv shows only read commands).
5. Given any mode, when it writes, then it writes $XDG_DATA_HOME/satelle/1x-archive/<stamp>/record.json (mode, repositories and origins, each commit with its parent and tag, files copied with SHA-256, the 1.x backlog items left, the 1.x branches listed, the printed commands, the binary's version) and a manifest of every copied file, and `satelle migrate-1x list` prints the records.
6. Given `--dry-run` on any mode, when it runs, then it prints every refusal, tag, commit, file and command and writes nothing (a test compares the checkouts, the archive root, $XDG_CONFIG_HOME and ~/.satelle/ before and after).
7. Given a record, when `satelle migrate-1x restore RECORD` runs, then it reverts each commit it made with git revert (new commits; no history rewritten), removes the members.local.toml entry it wrote, for self moves the Satelle 2 .satelle/ to the host archive and restores the archived machine-local files, and prints the 1.x `project add PATH` command and the process item removing the member; a test runs member, self and control and their restores and shows each tree's files equal to their state before the migration.
8. Given a record whose v2 member has a story in flight, or a host carrying the parked marker $XDG_DATA_HOME/satelle/1x-archive/parked.json, when restore runs, then it refuses naming the reason (a story in flight; 1.x parked on this host, SPEC 23.11, with the marker's item ID); a test shows it refuses with the marker present while the fixture 1.x binary is still first on PATH as satelle, and that with no marker and no 1.x binary (--v1-bin, satelle-1 or satelle on PATH reporting 1.x) it refuses with a different reason (no 1.x binary to return to), never "parked".
9. Given `satelle migrate-1x parked --record ITEM`, when it runs, then it writes the marker (the item ID, the time, the binary's version) and nothing else; `--clear` moves the marker into the archive with the unpark time, after which restore no longer refuses for parking; `--dry-run` writes nothing.
10. Given any mode, when it runs, then it edits no user-level file (~/.claude/, ~/.gemini/, ~/.satelle/, ~/.config/systemd/) (a test).
11. Given `satelle help commands` and docs/RUN.md, when read, then they document migrate-1x (parked included) and RUN.md's "Move a repository off Satelle 1.x" runbook names it.
12. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

01 (the v1 detection it shares with doctor); factory-01 (sto_ca6ecd82, done) for the members.local.toml entry.

## Out of scope

Changing the 1.x CLI or server. Carrying 1.x substrate content into the v2 control repository (a process item, by
SPEC Appendix F). Importing history (06, web-10). Uninstalling 1.x units (10).
