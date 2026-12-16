# 17 One factory transaction over a pluggable ledger store

**As** the factory owner,
**I want** the factory's command logic separated from where its ledger is stored,
**so that** the same code commits a command to state.json on a factory host and to Postgres at satelle-dev.

SPEC 22.4 decision 2. Can be built in parallel with 09 to 16.

## Acceptance criteria

1. Given the factory package, then every write goes through one store interface with two operations: load the state at head (sequence and hash), and commit new events after an expected head, which fails with a stale-head error when the head moved; the file store implements it with today's flock and atomic rename, and every existing test passes unchanged.
2. Given a command whose commit is refused as stale, then the factory reloads at the new head and runs the command again, at most 3 times, then fails saying the factory kept moving; its checks always run on the state it commits on.
3. Given one store contract test suite, then the file store passes it: append after head, refuse an append after a stale head, two concurrent committers of which exactly one wins, reload after a refusal, the chain verified on load, and the integrity failure on a changed record.
4. Given the change, then the local hub, satelle serve and the replicas behave exactly as before (the integration tests pass unchanged).
5. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`factory/store.go` (split update into load, apply, commit), a new `factory/ledgerstore.go` (the interface and the file store), `factory/store_test.go`, a contract suite under `factory/storetest/`.

## Out of scope

The Postgres store (18).
