# 18 satelle-dev keeps each factory's ledger in Postgres

**As** the factory owner,
**I want** the hosted hub's ledger in the satelle-2-db Postgres database, each command a compare-and-append on its factory's head, with appends announced to every server machine,
**so that** the server no longer depends on one machine and one volume for the record of the factory.

SPEC 22.4 decisions 1 to 4 and 8. Needs 17 and sto_55ac0cc2 (Postgres connection and migrations).

## Acceptance criteria

1. Given SATELLE_DEV_DATABASE_URL set, when satelle-dev starts, then its versioned migrations (under the advisory lock of sto_55ac0cc2) create hub_factories, hub_heads, hub_events (primary key factory and seq; UNIQUE (factory, prev_hash) and (factory, hash)), hub_snapshots and hub_blobs, and the Postgres store passes the contract suite of 17.
2. Given two satelle-dev processes on one database and one factory, when each applies 200 claims and renewals concurrently, then hub_events holds one unbroken chain, no lease is held twice, and every refused commit was retried or answered with its reason.
3. Given an append committed by one process, then a long poll (GET /v1/events?after=N&wait=25s) waiting on the other returns within 1s of the commit; given the listener connection dropped, then every waiting poll is woken and reads what it missed.
4. Given an UPDATE or DELETE on hub_events, or a head moved other than by an append, then the database refuses it (a trigger); given a chain altered by other means, then the factory refuses writes on load and says to run satelle doctor --fix.
5. Given 1,200 events, then hub_snapshots holds checkpoints at 500 and 1,000, and a starting process folds from the latest one, giving a state equal to a fold from the start.
6. Given SATELLE_DEV_DATABASE_URL unset, then satelle-dev keeps the ledger on the volume as today.
7. Given the URL's password, then it appears in no log line or error.
8. Postgres tests use SATELLE_TEST_POSTGRES_URL or a throwaway postgres:17-alpine container, as sto_55ac0cc2 sets up, and never skip; `make check` and `go test -race -count=1 ./...` pass.

## Files likely touched

A new `server/ledgerpg/` (store, migrations, notify listener), `server/server.go` (store selection), `hub/server.go` (long poll wake-up), `docs/HOSTING.md`.

## Out of scope

Blobs (19); importing a volume (20).
