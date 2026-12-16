# 24 Agent sessions run as a user that cannot read the driver's credentials

**As** the factory owner,
**I want** driven sessions started as a separate OS user that cannot read serve's hubs.toml, its runtime or other sessions' lease credentials,
**so that** an agent cannot borrow the driver's or a person's grant to record a transition.

SPEC 22.5 decision 7. A Level 1 setting of the factory host (SPEC 3.4); the kernel provides the launch and the check.

## Acceptance criteria

1. Given `[launchers] user = "satelle-agent"` in agents.toml, then the driver starts each session as that user (through the launcher's declared run-as command), with the worktree writable by it and SATELLE_TOKEN_FILE a copy of that session's lease credential readable only by it.
2. Given that setting, then serve's `$XDG_CONFIG_HOME/satelle/hubs.toml`, `.satelle/runtime/` and `runtime/credentials/` are mode 0700 or 0600 under serve's user, and serve refuses to start if any of them is readable by the agent user, naming the path.
3. Given doctor on the factory host, then it reports per check: agent user exists, cannot read hubs.toml, cannot read runtime/, cannot read another item's credential; and the overall verdict, enforced or attributable only.
4. [local] Given a session started as satelle-agent, when it tries to read hubs.toml or another item's credential, or to run satelle with the driver's grant, then the read fails and no command reaches the hub as the driver.
5. Given no `user` set, then sessions run as today and doctor reports attributable only.
6. `go test -race -count=1 ./...` and `go vet ./...` pass (the file-mode and refusal checks with fixtures; the cross-user test is [local]).

## Files likely touched

`kernel/process.go` (launchers user), `driver/launch.go`, `cmd/satelle/serve.go`, `cmd/satelle/doctor.go`, `hook/doctor.go`, `help/topics/workflows.md`, `docs/RUN.md`.

## Out of scope

Container or VM isolation (decision 11 stands for anything beyond a separate user).
