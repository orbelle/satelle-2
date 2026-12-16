# 10 A serve joined to a remote hub drives stories

**As** the factory owner,
**I want** satelle serve on a machine joined to the hosted hub to dispatch agent stations, with item leases held at the hub,
**so that** the factory keeps driving stories when its ledger is no longer on the factory host, and two machines never work the same story.

SPEC 22.1 decisions 1 and 2. Needs 09 and docs/stories-login/06.

## Acceptance criteria

1. Given a checkout joined to a hub (hub.local.toml) and a story placed at an agent station, when `satelle serve` runs there, then it selects, claims at the hub, prepares the worktree from the member's declared checkout and launches the session, and the hub's ledger records agent.selected, the claim and session.launch.
2. Given two joined machines running serve and one eligible story, when both sweep at once, then exactly one claim succeeds and the other's selection records the story as leased; no second session starts.
3. Given a dispatched session, then its environment holds SATELLE_TOKEN_FILE with a lease credential for its agent principal, item and epoch, and no device grant or person sign-in.
4. Given the session runs satelle push and satelle done, then both reach the hub and the station presents as with a local hub.
5. Given serve stopped and started again on the same machine, then it adopts its live sessions as today, renewing their leases at the hub.
6. Given the help text, then `satelle help commands` no longer says a joined serve drives only trains.
7. `go test -race -count=1 ./...` and `go vet ./...` pass, with a two-process test against a fixture hub.

## Files likely touched

`cmd/satelle/serve.go` (serveJoined runs the Driver), `driver/driver.go`, `driver/adopt.go`, `replica/`, `help/topics/commands.md`, `help/topics/sync.md`.

## Out of scope

Who runs gates and judges with several machines (11); offline behaviour (12).
