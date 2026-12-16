# 18 satelle-dev keeps each factory's ledger in Postgres

**As** the factory owner,
**I want** the hosted hub's ledger in the satelle-2-db Postgres database, each command a compare-and-append on its factory's head that stores the state with the events, and appends announced to every server machine,
**so that** the server no longer depends on one machine and one volume for the record of the factory.

SPEC 22.4 decisions 1 to 4 and 8. Needs 17 and sto_55ac0cc2 (Postgres connection and migrations).

## Acceptance criteria

1. Given SATELLE_DEV_DATABASE_URL set, when satelle-dev starts, then its versioned migrations (under the advisory lock of sto_55ac0cc2) create hub_factories (with an archived flag and the last verified sequence), hub_heads (head sequence and hash, and the sealed state at that head), hub_events (primary key factory and seq; UNIQUE (factory, prev_hash) and (factory, hash)) and hub_blobs, and the Postgres store passes the contract and parity suites of 17.
2. Given two satelle-dev processes on one database and one factory, each with its own cached State, when each applies 200 claims and renewals concurrently, then hub_events holds one unbroken chain, the head row's state is the state after its last event, no lease is held twice, and every refused commit was retried or answered with its reason.
3. Given an append committed by one process, then a long poll (GET /v1/events?after=N&wait=25s) waiting on the other returns within 1s of the commit; given the listener connection dropped, then every waiting poll is woken and reads what it missed.
4. Given an UPDATE or DELETE on hub_events, or any update of hub_heads other than a head move to a higher sequence whose event exists, then the database refuses it (a trigger); given a chain altered by other means, or a state whose seal or head binding fails, then the factory refuses writes on load and says to run satelle doctor --fix.
5. Given a process restarted, then it loads the factory's hub_heads row and every event into a full State, verifies the chain from hub_factories' last verified sequence to head and the state's seal and head binding, and serves with no fold; before each command it reads the head row and only the events after its cached head (17 AC 2), so a factory transaction never runs on a State without its events.
6. Given SATELLE_DEV_DATABASE_URL unset, then satelle-dev keeps the ledger on the volume as today.
7. Given the URL's password, then it appears in no log line or error.
8. Postgres tests use SATELLE_TEST_POSTGRES_URL or a throwaway postgres:17-alpine container, as sto_55ac0cc2 sets up, and never skip; `make check` and `go test -race -count=1 ./...` pass.

## Files likely touched

A new `server/ledgerpg/` (store, migrations, notify listener), `server/server.go` (store selection), `hub/server.go` (long poll wake-up), `docs/HOSTING.md`.

## Out of scope

Blobs (19); importing a volume (20); rebuilding state from events.
