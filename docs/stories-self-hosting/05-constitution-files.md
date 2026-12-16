# 05 The factory's and each member's constitution

**As** an agent working in any repository of a factory,
**I want** the factory's constitution and my member's constitution read from the applied policy,
**so that** I know what the repository is, where its boundaries are and which rules stand, without anyone pasting it in.

SPEC 22.2 decisions 1 and 3.

## Acceptance criteria

1. Given `.satelle/constitution.md` and `.satelle/members/satelle-2/constitution.md` committed at the applied revision, when `satelle constitution --member satelle-2` runs, then it prints the factory's text then the member's, each under a heading naming its file, read with git show at the applied revision; with no `--member` it prints the factory's only.
2. Given an edit to either file in the working tree that is not applied, then `satelle constitution` prints the applied text, not the edit.
3. Given `.satelle/members/other/constitution.md` where `other` is not a declared member, or a constitution that is a symlink or a directory, or one above 8 KB, then `satelle validate` errors with file, consequence and repair.
4. Given a policy with workflows and no `.satelle/constitution.md`, then validate advises `no-constitution`; given a constitution above 4 KB, it advises `long-constitution`; both can be accepted with `satelle advisory accept`.
5. Given TOML front matter with `title` and `summary`, then both are parsed and shown; an unknown front matter key is an error; a file without front matter is accepted and its first heading is its title.
6. Given a single-repository factory, then only `.satelle/constitution.md` applies, and `--member self` prints the same.
7. Given a remote `policy.apply` (the joined CLI uploads the policy files), then `.satelle/constitution.md` and `.satelle/members/*/constitution.md` are uploaded with the TOML files (today policy/load.go processFile and the upload take `.toml` only), so the hub runs the same constitution errors and advisories as a local validate.
8. `satelle help` has a constitution topic stating what it is, where it lives, how it reaches sessions and how it changes; `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`policy/load.go` and `policy/git.go` (constitution files at the revision and in uploads), `hub/server.go` (remote apply), `kernel/declarations.go` (diagnostics), `factory/advisory.go`, `cmd/satelle/main.go` and a new `cmd/satelle/constitution.go`, `help/topics/constitution.md` (new), `policy/packs/kaikaku/constitution.md` (front matter).

## Out of scope

Delivery to prompts (06) and hooks (07).
