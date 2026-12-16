# 24 Agent sessions run as a user that cannot read the driver's credentials

**As** the factory owner,
**I want** driven sessions started as a separate OS user, each with its own session directory, that cannot read serve's hubs.toml, its runtime or its replica,
**so that** an agent cannot borrow the driver's or a person's grant to record a transition.

SPEC 22.5 decision 7. A Level 1 setting of the factory host (SPEC 3.4); the kernel provides the launch, the session boundary and the check. Needs a hub over /v1 (the factory joined to a hub, p4) and 21.

## Acceptance criteria

1. Given `.satelle/serve.local.toml` (git-ignored, machine-local) with `[sessions] user = "satelle-agent"`, its group, a sessions directory and `run_as` (for example `["sudo", "-n", "-u", "satelle-agent", "--"]`), then the driver starts each session through run_as as that user; a `user` or `run_as` key in tracked agents.toml or satelle.toml is a validate error naming the local file.
2. Given that setting, then serve creates `<dir>/<item>-<epoch>/` (the agent group, setgid, 2770) and writes the session's lease file, prompt (`{prompt_file}`), generated harness settings (`{settings}`) and lease credential there (0640); the session reads nothing from `.satelle/runtime/`.
3. Given a session's satelle commands and hooks (commit, push, done, context, ask, fault, `hook claude ...`), then they keep their replica, outbox and hook state in the directory SATELLE_RUNTIME names and reach the hub with SATELLE_HUB and SATELLE_TOKEN_FILE; none opens `.satelle/runtime/` (today hook/claude.go and cmd/satelle/kernel.go open it with replica.Open).
4. Given that setting, then serve's `$XDG_CONFIG_HOME/satelle/hubs.toml` (0600) and `.satelle/runtime/` (0700) are under serve's user, and serve refuses to start if any is readable by the agent user, naming the path; serve refuses the setting on a checkout whose hub is the local file store, saying the sessions would need to write its ledger.
5. Given that setting, then each session's workspace is a standalone clone with its own .git, made through run_as as the agent user from the member's origin and brought to the hub's recorded pushed revision at each dispatch, not a linked worktree (today gitx.EnsureWorktree runs git worktree add, sharing the member checkout's .git, which the agent user would need to write, and whose config and hooks serve then runs). The member and control checkouts stay read-only to the agent user; satelle commit and satelle push work in the clone; serve runs no git in it (its gates, rebase and trains use serve's own worktrees after fetching the pushed branch from origin, never from the clone), and its tree checks (reconcile, treeSafe, cleanAt) run through run_as. A test plants core.fsmonitor and a post-checkout hook in a session's clone and finds that nothing serve runs executes them. A member with no origin is refused in this mode, naming it.
6. Given the agent user, then it can read the control checkout (git show at the applied revision) and push story branches with its own forge credential; doctor checks each.
7. Given doctor on the factory host, then it reports per check: agent user exists, cannot read hubs.toml, cannot read runtime/, the session directories' modes, the checkouts readable, the push credential present; and the overall verdict, enforced or attributable only.
8. [local] Given a session started as satelle-agent, when it tries to read hubs.toml or runtime/, or to run satelle with the driver's grant, then the read fails and no command reaches the hub as the driver.
9. Given no setting, then sessions run as today and doctor reports attributable only.
10. `go test -race -count=1 ./...` and `go vet ./...` pass (file modes, refusals and the session directory and clone with fixtures; the cross-user test is [local]).

## Files likely touched

`cmd/satelle/serve.go`, `driver/driver.go` and `driver/launch.go` (session directory, run_as), `hook/claude.go` and `cmd/satelle/kernel.go` (SATELLE_RUNTIME), `replica/`, `worktree/`, `gitx/worktree.go` (a clone for separated sessions), `driver/rebase.go` and `driver/train.go` (serve's own worktrees), `policy/load.go` (the tracked-key error), `cmd/satelle/doctor.go`, `hook/doctor.go`, `docs/RUN.md`.

## Out of scope

Container or VM isolation, and one user per session (SPEC 22.5, rejected): decision 11 stands for anything beyond a separate user.
