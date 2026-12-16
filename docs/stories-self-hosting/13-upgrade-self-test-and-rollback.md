# 13 Self-test a new build before the swap, and roll back a bad one without running it

**As** the owner of the factory that builds Satelle,
**I want** a landed build of satelle tested by itself before it replaces the running driver, and replaced by the previous build if it fails after, even if it cannot start at all,
**so that** the driver upgrades itself after every landing and never breaks itself doing it.

SPEC 22.1 decision 5. Builds on driver/reload.go and post-land stations.

## Acceptance criteria

1. Given `satelle serve --self-test` in a joined or local control checkout, then it loads the applied policy at the hub's applied revision, opens the replica read-only, verifies the chain and the sealed snapshot, makes one dry sweep that selects and plans without sending a command or launching anything, checks the hub's /v1 protocol version, prints what it checked and exits 0; any failure exits 1 naming it, and the ledger is unchanged in both cases.
2. Given a post-land run station declaring `settle = "upgrade"`, when its command passes, then the step records the installed executable's digest on the candidate and the candidate stays at the station, in flight; given driver.upgraded for that digest, it moves to the station's next; given driver.rolled-back for it, a fault with cause `upgrade` is recorded on it and it holds at the station with the evidence. An unknown settle value is a validate error, and so is `settle = "upgrade"` while `[driver] reload` lacks "binary".
3. Given a settle = "upgrade" step whose command passes but whose installed digest equals the digest the driver runs (Reloader.Running), as for satelle-2-infra's install that installs nothing, then the step moves the candidate to next in the same transaction, without waiting for driver.upgraded, and the member's train lock is released.
4. Given a step that installed a new digest, then the candidate is marked awaiting that upgrade: the train sweep does not claim it or rerun its install, and factory.RecordTrain refuses another install step for it, until driver.upgraded or driver.rolled-back for that digest. A test reloads into a fixture build and runs its first three sweeps: the install command runs once in total and the candidate moves to next on driver.upgraded. Given an upgrade still awaited after the infrastructure bound (6h), then the candidate holds as infrastructure naming the digest.
5. Given a running serve with `[driver] reload = ["binary"]`, when its executable is replaced, then before exec it writes `runtime/driver-upgrade.json` with the from and to digests, the previous binary's path, the candidate whose install step recorded the to digest, and the deadline (now plus `[driver] health`, default 2m).
6. Given the new image completes three sweeps that reach the hub before the deadline, then it records `driver.upgraded` (host, from, to, build commit, candidate) at the hub and removes the file. Given a fixture hub unreachable for 90s inside the window, then those ticks do not count, the deadline moves by the outage, the build is not rolled back, and a re-execution due while the hub is unreachable waits for it.
7. Given an image that has not completed its window by the deadline, then it exits with status 75; given an image that stops completing sweeps, then the systemd watchdog (WatchdogSec, pinged once per completed sweep) kills it.
8. Given the guard script (POSIX sh, placed beside the binary by the install contract) run as the service's ExecStartPre, when a service start finds an unsettled attempt in driver-upgrade.json, then it restores satelle.prev to the executable path and marks the attempt rolled back without running the new binary; the restored serve then records `driver.rolled-back` (to digest, the exit status the service reports) and the candidate's fault, and removes the file. Fixture binaries that panic in init, reject their flags, exit 1 at once and hang each end with the previous binary running.
9. Given an unsettled attempt, then the install contract refuses to replace satelle.prev (the reference install script exits non-zero naming the pending attempt), and `satelle doctor` reports the attempt.
10. Given the restored build running, then the failing digest is not tried again until the executable's content changes.
11. Given a `[driver] health` that is not a duration, then validate errors.
12. Given the change, then `satelle help release` documents the install contract (build the landed sha, run the staged binary's `serve --self-test`, refuse while an attempt is pending, place the guard script, rename into place keeping `satelle.prev`), and docs/RUN.md documents the user unit (Restart=always, WatchdogSec, ExecStartPre running the guard); without the unit, serve warns at reload that rollback is best effort and doctor reports it.
13. `go test -race -count=1 ./...` and `go vet ./...` pass, with the fixture executables of AC 8.

## Files likely touched

`driver/reload.go`, `driver/train.go` (settle), `cmd/satelle/serve.go` (--self-test, health timer, watchdog ping), `kernel/declarations.go` ([driver] health, station settle), `factory/driver.go` and `factory/train.go` (driver.upgraded, driver.rolled-back, settle), `scripts/upgrade-guard.sh` (new), `help/topics/release.md`, `help/topics/commands.md`, `docs/RUN.md`.

## Out of scope

The factory's install script itself (p3); standby hosts (16); hosts without systemd (best effort, reported).
