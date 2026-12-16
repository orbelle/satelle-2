# 22 Transitions are computed by the kernel from recorded gate results

**As** the factory owner,
**I want** no command, the driver's included, to name where an item goes, and an agent's commands to change no station or state,
**so that** a story moves from one station to the next only because its gates passed, as the kernel computes it.

SPEC 22.5 decisions 1 to 3.

## Acceptance criteria

1. Given a leased item at code, when its session presents (satelle done), then the ledger records the presentation (revision, base, policy, epoch) and ends the lease, and the item's station is still code; it is at its next station only after the driver records passing results for every gate of code on that presentation.
2. Given an agent's request.ask or fault.record on its item, then the hub records the request or report and ends the lease (and in enforce fences it), and the item's state is unchanged until the driver's next sweep records waiting or held; the agent's command carries no target state, and a body naming one is refused as malformed.
3. Given the driver records a passing result for one of two gates of a station, then the item does not move; given the second passes for the same presentation, it moves to the station's declared next in the same transaction.
4. Given a rejecting result within rounds, then the item returns by the station's declared return; given rounds spent, it holds; in neither case does the command name the target.
5. Given a gate result for a presentation that is not the item's current one, for a station the item is not at, or for a gate the station does not declare, then the hub refuses it and the item is unchanged.
6. Given the hub's protocol, then no operation takes a target station or state for an item, and a test asserts it over every operation's request type.
7. Given a local file hub, then the same rules hold for every command the CLI sends (the factory transaction is the same code).
8. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`factory/lease.go` (ask and fault leave state to the driver), `factory/driver.go` and `factory/checks.go` (results and the computed move), `factory/andon.go`, `hub/protocol.go`, `driver/driver.go` (records waiting and held from reports), `help/topics/gates.md`.

## Out of scope

Credential kinds (21).
