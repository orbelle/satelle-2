# 09 Every driver act is a hub command

**As** the factory owner moving the ledger to the hosted hub,
**I want** the driver to record its acts through one interface that a remote hub serves as well as the local store,
**so that** a driver on any machine records exactly what a local one does, under the hub's one transaction.

SPEC 22.1 decision 1.

## Acceptance criteria

1. Given the driver package, then every ledger write it makes goes through one driver-ledger interface, and `factory.Factory` implements it with no behaviour change (the existing driver, judge and train tests pass unchanged).
2. Given a joined replica, then it implements the same interface with /v1 commands for agent.selected, agent.unavailable, agent.recovered, launch hold and release, lease.lapse, driver.wait, driver.hold, gate result, judge verdict, rebase and rebase conflict records, and run adoption, each applied at the hub by the same factory method.
3. Given each new command, then the hub requires the actor to hold role driver and refuses an epoch that is not the item's current one with 409 fenced; a lease credential (SPEC 17.3) is refused with 403.
4. Given a fixture hub and two replicas, when one records a lapse for item X at epoch E, then the other's next pull shows it, and a lapse for X at E sent again is refused as fenced.
5. Given evidence blobs a command names, then the client uploads them first (PUT /v1/blobs) and the hub refuses a command naming a blob it does not hold.
6. Given an older hub without these commands, then the client's command is refused with the hub's protocol version named, and the driver says the hub must be upgraded.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`driver/` (a ledger interface replacing `*factory.Factory` fields), `hub/protocol.go`, `hub/server.go`, `hub/client.go`, `replica/store.go`, `replica/sync.go`, `factory/driver.go`, `docs/SPEC-APPENDIX.md` (appendix D commands).

## Out of scope

Running the full driver joined (10); the driver lease (11).
