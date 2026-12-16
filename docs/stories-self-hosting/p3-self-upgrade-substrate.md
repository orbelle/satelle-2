# P3 Install the landed build after every satelle-2 landing (process item)

**As** the owner of the factory that builds Satelle,
**I want** the release workflow to install each landed satelle-2 build and the driver to reload into it,
**so that** a landed fix to the driver takes effect without a person (completing sto_b1e83108).

Process item in satelle-2-factory after 13 and 14 land and are installed (SPEC 22.1 decision 5).

## Acceptance criteria

1. Given the item, then `.satelle/scripts/install.sh` builds `{sha}` of satelle-2 in a clean detached worktree into a staging path, runs the staged binary's `serve --self-test` from the control checkout, refuses to start while `runtime/driver-upgrade.json` names an unsettled attempt, places the guard script of 13 beside the binary, and only on success renames it into the driver's executable path keeping `satelle.prev`; it prints each step and exits non-zero on any failure, leaving the running binary untouched.
2. Given the item, then `[members.satelle-2.commands] install = "sh {scripts}/install.sh {sha}"`, and `land` uses `{scripts}` instead of the host path.
3. Given the item, then release.toml (a new version, in-flight candidates mapped) adds `install = { action = "run", command = "install", settle = "upgrade", rounds = 2, next = "done" }` after release, so a candidate is done only once its build has passed the health window, and a rollback holds it at install with a fault. A workflow's stations are the same for every member, so satelle-2-infra, whose candidates pass the station too, declares an install command that prints that it installs nothing and exits 0 (later, its deploy); since that changes no executable, the step moves its candidate to done at once (13 AC 3) and never waits for a reload, and a satelle-2 candidate whose install is running its health window is not run again by the new image's sweeps (13 AC 4).
4. Given the item, then satelle.toml sets `[driver] reload = ["binary"]` and `health = "2m"`.
5. Given the factory host, then the owner has installed the user unit of 13 (Restart=always, WatchdogSec, ExecStartPre running the guard) as Level 1 setup before apply (docs/RUN.md); it is host configuration, not part of the item.
6. Given a candidate landing on satelle-2 after apply, then status shows the install station passing and driver.upgraded recorded, with no person acting.

## Out of scope

Deploying satelle-dev (README question 8).
