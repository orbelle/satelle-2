# 13 Self-test a new build before the swap, and roll back a bad one

**As** the owner of the factory that builds Satelle,
**I want** a landed build of satelle tested by itself before it replaces the running driver, and replaced by the previous build if it fails after,
**so that** the driver upgrades itself after every landing and never breaks itself doing it.

SPEC 22.1 decision 5. Builds on driver/reload.go and post-land stations.

## Acceptance criteria

1. Given `satelle serve --self-test` in a joined or local control checkout, then it loads the applied policy at the hub's applied revision, opens the replica read-only, verifies the chain, folds the snapshot, makes one dry sweep that selects and plans without sending a command or launching anything, checks the hub's /v1 protocol version, prints what it checked and exits 0; any failure exits 1 naming it, and the ledger is unchanged in both cases.
2. Given a running serve with `[driver] reload = ["binary"]`, when its executable is replaced, then before exec it writes `runtime/driver-upgrade.json` with the from and to digests, the previous binary's path and the time.
3. Given the new image completes three sweeps that reach the hub within `[driver] health` (default 2m), then it records `driver.upgraded` (host, from, to, build commit) at the hub and removes the file.
4. Given a new image that exits, panics or does not finish its window, when serve starts next (restarted by its supervisor), then before opening the ledger it finds the unhealthy attempt, renames the previous binary back to the executable path, re-executes it, records `driver.rolled-back` with the evidence, and records a fault with cause `upgrade` on the candidate named in the file.
5. Given the restored build running, then the failing digest is not tried again until the executable's content changes.
6. Given a `[driver] health` that is not a duration, then validate errors.
7. Given the change, then `satelle help release` documents an install command contract: build the landed sha, run the staged binary's `serve --self-test`, then rename it into place keeping `satelle.prev`.
8. `go test -race -count=1 ./...` and `go vet ./...` pass, with a fixture executable that fails after exec.

## Files likely touched

`driver/reload.go`, `cmd/satelle/serve.go` (--self-test, start check), `kernel/declarations.go` ([driver] health), `factory/driver.go` (driver.upgraded, driver.rolled-back), `help/topics/release.md`, `help/topics/commands.md`.

## Out of scope

The install script itself (p3); standby hosts (16).
