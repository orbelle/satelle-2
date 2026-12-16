# 10 A serve joined to a remote hub drives stories

**As** the factory owner,
**I want** satelle serve on a machine joined to the hosted hub to dispatch agent stations, with item leases held at the hub,
**so that** the factory keeps driving stories when its ledger is no longer on the factory host, and two machines never work the same story.

SPEC 22.1 decisions 1 and 2. Needs 09 and docs/stories-login/06.

## Acceptance criteria

1. Given a checkout joined to a hub (hub.local.toml) and a story placed at an agent station, when `satelle serve` runs there, then it selects, claims at the hub, prepares the worktree from the member's declared checkout and launches the session, and the hub's ledger records agent.selected, the claim and session.launch.
2. Given two joined machines running serve and one eligible story, when both sweep at once, then exactly one claim succeeds and the other's selection records the story as leased; no second session starts.
3. Given a dispatched session, then the driver claimed for its agent principal with the driver principal's credential, exchanged its own grant for a lease credential for (agent principal, item, epoch), and the session's environment holds SATELLE_TOKEN_FILE with it and no device grant or person sign-in; the host's hubs.toml holds a device grant for the driver principal only.
4. Given the session runs satelle push and satelle done, then both reach the hub and the station presents as with a local hub.
5. Given serve stopped and started again on the same machine, then it adopts its live sessions as today, renewing their leases at the hub.
6. Given machine A holding story X at epoch E with its session running, when A loses the network or crashes past the lease, then the primary records lease.lapse and machine B claims X at E+1 without waiting for A, recording A's run as superseded; when A returns, its renewal is refused as fenced, it stops its session through its launcher, keeps unpushed commits as orphan/X-E and never reuses that tree for E+1; and a claim on A for X while A's own earlier run is unconfirmed is still refused until A confirms it stopped.
7. Given the help text, then `satelle help commands` no longer says a joined serve drives only trains.
8. `go test -race -count=1 ./...` and `go vet ./...` pass, with two-process tests against a fixture hub (AC 2 and 6).

## Files likely touched

`cmd/satelle/serve.go` (serveJoined runs the Driver), `factory/lease.go` (unresolved runs block claims per host), `driver/reload.go`, `driver/driver.go`, `driver/adopt.go`, `replica/`, `help/topics/commands.md`, `help/topics/sync.md`.

## Out of scope

Who runs gates and judges with several machines (11); offline behaviour (12).
