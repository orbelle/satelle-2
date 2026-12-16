# 17 One factory transaction over a pluggable ledger store

**As** the factory owner,
**I want** the factory's command logic separated from where its ledger is stored,
**so that** the same code commits a command to state.json on a factory host and to Postgres at satelle-dev.

SPEC 22.4 decisions 1 and 2. Can be built in parallel with 09 to 16.

## Acceptance criteria

1. Given the factory package, then every write goes through one store interface with three operations: load the head (the sealed state with its head sequence and hash), read events (after a sequence, up to a limit), and commit new events together with the new sealed state (without events) after an expected head, which fails with a stale-head error when the head moved. The file store implements it with today's flock and atomic rename (state.json already holds both), and every existing test passes unchanged.
2. Given any store, then a factory transaction always runs on a full factory.State whose Events hold the whole chain to the loaded head, because kernel code reads history in its transactions (hub.Position.Check; State.append, sealed and validateState in factory/store.go; ReviewPresentation and verdictEvent, lapses, countSignature and citeFaults, RecordLate and RecordOrphan, landedRevision, Arrived). A store that keeps a cached State catches it up before each transaction with the events after its cached head, verified onto its chain. hub.Position.Check refuses, rather than panics on, a base whose sequence is beyond the events it holds.
3. Given a command whose commit is refused as stale, then the factory reloads at the new head and runs the command again, at most 3 times, then fails saying the factory kept moving; its checks always run on the state it commits on.
4. Given one store contract test suite, then the file store passes it: event reads after a sequence and up to a limit, append after head, refuse an append after a stale head, two concurrent committers of which exactly one wins, reload after a refusal, the chain verified on load, a committed state bound to its head (its sequence and hash equal the last event's), and the integrity failure on a changed record or a changed state.
5. Given one command sequence run against two stores, then the sealed states after each command are byte-identical (a parity suite that 18 also runs). The sequence exercises every history reader against each store, with the store's cache dropped and rebuilt between commands so a cache cannot hide a missing read: a /v1 command carrying a base (Position.Check), a review and satelle land (ReviewPresentation, verdictEvent), two lapses to abandonment (lapses), repeat faults opening a correction (countSignature, citeFaults), a late observation and an orphan (RecordLate, RecordOrphan), an apply from the station (landedRevision) and a train ordering two stories (Arrived).
6. Given the change, then the local hub, satelle serve and the replicas behave exactly as before (the integration tests pass unchanged).
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`factory/store.go` (split update into load, apply, commit), `hub/protocol.go` (Position.Check bounds), a new `factory/ledgerstore.go` (the interface and the file store), `factory/store_test.go`, a contract and parity suite under `factory/storetest/`.

## Out of scope

The Postgres store (18); a fold of state from events (SPEC 22.4: events carry digests, so the state is stored).
