# 23 No agent can write the ledger directly

**As** the factory owner,
**I want** the hub's ledger reachable only through /v1, a machine's tampered replica to change nothing at the hub, and a local file ledger's weakness reported plainly,
**so that** an agent that cannot use a command cannot get around it by writing the record.

SPEC 22.5 decision 6. Needs 18 (Postgres ledger).

## Acceptance criteria

1. Given a joined machine, when its replica's events or snapshot are rewritten with recomputed hashes (a fixture playing an agent with the OS user's rights) to move an item to approved, then the hub's head and the item's station are unchanged, and the machine's next pull finds the chain differs from the hub's and quarantines the replica (SPEC 7), refusing commands until satelle pull --reset.
2. Given a joined checkout, then every satelle command that would write the ledger goes to /v1; the local store refuses writes on a joined replica (factory.update), and a test asserts it for every factory write method.
3. Given satelle-dev with Postgres, then the database role is used only by satelle-dev, the URL is read only from its environment, and no /v1 response, log or error contains it (a test asserts this with a fixture URL).
4. Given a local file hub, then `satelle doctor` reports "transitions attributable, not enforced: the ledger is writable by the agents' OS user" when the runtime directory is owned by the user the launchers run sessions as, and reports enforced only when the hub is elsewhere and sessions run as a separate user (24).
5. Given a local file hub whose state.json is rewritten with a valid recomputed integrity digest, then a test documents that it is accepted (the known limit), so the limit is tested, not assumed.
6. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`replica/sync.go` (quarantine path), `factory/store.go`, `server/ledgerpg/`, `cmd/satelle/doctor.go`, `help/topics/sync.md`.

## Out of scope

OS separation itself (24).
