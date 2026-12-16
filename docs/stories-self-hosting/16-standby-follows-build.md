# 16 Standby hosts install the build the primary upgraded to

**As** the factory owner with more than one machine,
**I want** each standby serve to install the build the primary moved to,
**so that** every machine runs the landed driver without a person rebuilding it.

SPEC 22.1 decision 5.

## Acceptance criteria

1. Given a standby running build A and a driver.upgraded event for build B on the primary, then between sweeps the standby runs its member's install command for B with the same placeholders as the post-land station, and the self-test, swap, reload and health window of 13 follow.
2. Given the install command fails on the standby, then it records a fault with cause upgrade against its host (not the candidate), keeps running A and does not try B again until a newer driver.upgraded.
3. Given `[driver] follow = false`, then standbys never install and status shows them behind.
4. Given status and tui, then each host's build and whether it is behind the primary are shown.
5. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`driver/reload.go`, `driver/driver.go`, `kernel/declarations.go` ([driver] follow), `frame/frame.go`, `tui/render.go`.

## Out of scope

Hosts of different operating systems (Linux first, SPEC 20).
