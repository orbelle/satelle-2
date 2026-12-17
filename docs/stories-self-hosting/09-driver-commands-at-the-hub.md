# 09 Every driver act is a hub command

**As** the factory owner moving the ledger to the hosted hub,
**I want** the driver to record its acts through one interface that a remote hub serves as well as the local store,
**so that** a driver on any machine records exactly what a local one does, under the hub's one transaction.

SPEC 22.1 decision 1, SPEC 22.5 decision 3. Needs docs/stories-login/06 (lease credentials), for the refusal in AC 6.

## Acceptance criteria

1. Given the driver package, then every ledger write it makes goes through one driver-ledger interface, and `factory.Factory` implements it with no behaviour change (the existing driver, judge and train tests pass unchanged).
2. Given a joined replica, then it implements the same interface with /v1 commands for agent.selected, agent.unavailable, agent.recovered, launch hold and release, lease.lapse, driver.wait, driver.hold, gate results, judge verdict, rebase and rebase conflict records, and run adoption, each applied at the hub by the same factory method.
3. Given a dispatch, then claim carries the selection and the agent principal it is for, and session.launch and session.state have dispatched forms; today `OpLaunch` and `OpRunState` reach only `LaunchInteractive` and `SetOwnRunState`, which refuse a dispatched session (factory/driver.go), and `OpClaim` drops `Selection` (hub/protocol.go).
4. Given a claim by the driver principal for agent principal P, then the hub refuses it unless P is declared and holds the station's role, and otherwise records the lease with owner P and dispatcher the driver principal and its host; renew, worktree, session.launch, session.state, lease.orphan and release by the driver principal are accepted for that lease (the fence accepts the owner or the dispatcher) and refused for a lease it did not dispatch.
5. Given the factory methods that take a `before *State` (RecordChecks, AdvanceUngated, RecordRebase, RecordRebaseConflict), then their commands carry the preconditions as values (item epoch, presented revision, policy revision, and the driver epoch once 11 lands), the hub refuses with 409 a command whose precondition no longer holds, and the local store checks the same values, so both paths share one check.
6. Given each new command, then the hub requires the actor to hold role driver and refuses an epoch that is not the item's current one with 409 fenced; a lease credential is refused with 403.
7. Given a fixture hub and two replicas, when one records a lapse for item X at epoch E, then the other's next pull shows it, and a lapse for X at E sent again is refused as fenced.
8. Given evidence blobs a command names, then the client uploads them first (PUT /v1/blobs) and the hub refuses a command naming a blob it does not hold.
9. Given an older hub without these commands, then the client's command is refused with the hub's protocol version named, and the driver says the hub must be upgraded.
10. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`driver/` (a ledger interface replacing `*factory.Factory` fields), `factory/lease.go` (claim for a principal, dispatcher, fence), `factory/driver.go` (dispatched launch and run state), `factory/checks.go` and `factory/rebase.go` (value preconditions), `hub/protocol.go`, `hub/server.go`, `hub/client.go`, `replica/store.go`, `replica/sync.go`, `docs/SPEC-APPENDIX.md` (appendix D commands).

## Out of scope

Running the full driver joined (10); the driver lease (11); the authority table (21).
